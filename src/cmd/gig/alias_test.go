package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"
)

// aliasEntry mirrors one `gig alias ls --json` element.
type aliasEntry struct {
	Name   string `json:"name"`
	Role   string `json:"role"`
	Source string `json:"source"`
}

// aliasEnvelope is the success envelope of a `gig alias` command.
type aliasEnvelope struct {
	Schema   int             `json:"schema"`
	Result   json.RawMessage `json:"result"`
	Sources  json.RawMessage `json:"sources"`
	Warnings []string        `json:"warnings"`
}

// aliasOK runs `gig alias <args> --json`, requires exit 0 and decodes stdout.
func aliasOK(t *testing.T, o opts, args ...string) (aliasEnvelope, result) {
	t.Helper()
	r := runEnv(t, o, append(append([]string{"alias"}, args...), "--json")...)
	if r.exit != 0 {
		t.Fatalf("gig alias %v: exit %d, stderr %q, stdout %q", args, r.exit, r.stderr, r.stdout)
	}
	var env aliasEnvelope
	if err := json.Unmarshal([]byte(r.stdout), &env); err != nil {
		t.Fatalf("gig alias %v: stdout is not one JSON object: %v\n%s", args, err, r.stdout)
	}
	if env.Schema != 1 || env.Sources != nil || env.Warnings == nil {
		t.Errorf("gig alias %v: envelope = %s; want schema 1, no sources, warnings array", args, r.stdout)
	}
	return env, r
}

func aliasList(t *testing.T, o opts) []aliasEntry {
	t.Helper()
	env, _ := aliasOK(t, o, "ls")
	var list []aliasEntry
	if err := json.Unmarshal(env.Result, &list); err != nil {
		t.Fatalf("alias ls result is not an array: %v\n%s", err, env.Result)
	}
	return list
}

func aliasPath(home string) string {
	return filepath.Join(home, ".config", "gig", "aliases.yaml")
}

func writeAliases(t *testing.T, home, body string) string {
	t.Helper()
	return writeFile(t, aliasPath(home), body)
}

// R7: no file lists the three shipped aliases, sorted by name.
func TestAliasLs_ShippedDefaults(t *testing.T) {
	want := []aliasEntry{
		{"quick", "fast", "shipped"},
		{"research", "session", "shipped"},
		{"think", "session", "shipped"},
	}
	if got := aliasList(t, opts{}); !reflect.DeepEqual(got, want) {
		t.Errorf("alias ls = %+v, want %+v", got, want)
	}
}

// R7: aligned ALIAS / ROLE / SOURCE columns under a header row.
func TestAliasLs_HumanColumns(t *testing.T) {
	home := t.TempDir()
	writeAliases(t, home, "aliases:\n  plan: orchestrator\n  think: null\n")
	r := runEnv(t, opts{home: home}, "alias", "ls")
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	lines := strings.Split(strings.TrimRight(r.stdout, "\n"), "\n")
	want := [][]string{
		{"ALIAS", "ROLE", "SOURCE"},
		{"plan", "orchestrator", "user"},
		{"quick", "fast", "shipped"},
		{"research", "session", "shipped"},
		{"think", "session", "disabled"},
	}
	if len(lines) != len(want) {
		t.Fatalf("want %d lines, got %d:\n%s", len(want), len(lines), r.stdout)
	}
	sourceCol := -1
	for i, row := range want {
		if fields := strings.Fields(lines[i]); !reflect.DeepEqual(fields, row) {
			t.Errorf("line %d = %q, want %v", i, lines[i], row)
			continue
		}
		col := strings.LastIndex(lines[i], row[2])
		if sourceCol == -1 {
			sourceCol = col
		} else if col != sourceCol {
			t.Errorf("line %d: SOURCE at column %d, others at %d", i, col, sourceCol)
		}
	}
}

// R7: a user file adds, repoints and disables entries.
func TestAliasLs_OverlayStates(t *testing.T) {
	home := t.TempDir()
	writeAliases(t, home, "aliases:\n  think: null\n  plan: orchestrator\n  quick: worker\n")
	want := []aliasEntry{
		{"plan", "orchestrator", "user"},
		{"quick", "worker", "user"},
		{"research", "session", "shipped"},
		{"think", "session", "disabled"},
	}
	if got := aliasList(t, opts{home: home}); !reflect.DeepEqual(got, want) {
		t.Errorf("alias ls = %+v, want %+v", got, want)
	}
}

// R3/R7: a registered role shadows a shipped alias silently and the row shows
// it as shadowed.
func TestAliasLs_Shadowed(t *testing.T) {
	o := opts{home: t.TempDir()}
	roleOK(t, o, "add", "research", "--by", "t")
	env, r := aliasOK(t, o, "ls")
	if r.stderr != "" {
		t.Errorf("stderr = %q, want no alias warning for a shadowed shipped alias", r.stderr)
	}
	var list []aliasEntry
	if err := json.Unmarshal(env.Result, &list); err != nil {
		t.Fatal(err)
	}
	byName := map[string]aliasEntry{}
	for _, e := range list {
		byName[e.Name] = e
	}
	if got, want := byName["research"], (aliasEntry{"research", "session", "shadowed"}); got != want {
		t.Errorf("research = %+v, want %+v", got, want)
	}
}

// R4: read warnings appear only in `gig alias`; a broken file never adds a
// warning to a contract command.
func TestAlias_WarningsStayInAliasCommands(t *testing.T) {
	home := t.TempDir()
	path := writeAliases(t, home, "not: [valid\n")
	o := opts{home: home}
	_, r := aliasOK(t, o, "ls")
	if !strings.Contains(r.stderr, "skipping "+path+":") {
		t.Errorf("stderr = %q, want the skip warning", r.stderr)
	}
	who := runEnv(t, o, "who", "--json")
	if who.exit != 0 {
		t.Fatalf("who --json: exit %d, stderr %q", who.exit, who.stderr)
	}
	if strings.Contains(who.stderr, "aliases.yaml") {
		t.Errorf("who stderr = %q, want no alias warning", who.stderr)
	}
	var env struct {
		Warnings []string `json:"warnings"`
	}
	if err := json.Unmarshal([]byte(who.stdout), &env); err != nil {
		t.Fatal(err)
	}
	for _, w := range env.Warnings {
		if strings.Contains(w, "aliases.yaml") {
			t.Errorf("who warnings = %q, want no alias warning", env.Warnings)
		}
	}
}

// R8: add writes the entry and the word expands to the role.
func TestAliasAdd_Expands(t *testing.T) {
	f := newFake(t)
	f.agent("claude")
	o := f.opts()
	r := runEnv(t, o, "alias", "add", "plan", "orchestrator")
	path := aliasPath(o.home)
	if want := `saved alias "plan" for "orchestrator" (` + path + ")\n"; r.exit != 0 || r.stdout != want || r.stderr != "" {
		t.Fatalf("exit %d, stdout %q, stderr %q; want %q", r.exit, r.stdout, r.stderr, want)
	}
	if got, want := readFile(t, path), "aliases:\n  plan: orchestrator\n"; got != want {
		t.Errorf("aliases.yaml = %q, want %q", got, want)
	}
	want := runEnv(t, o, "start", "orchestrator")
	wantArgv := f.read("argv")
	got := runEnv(t, o, "plan")
	gotArgv := f.read("argv")
	if got != want || gotArgv != wantArgv {
		t.Errorf("gig plan = %+v (argv %q), want gig start orchestrator = %+v (argv %q)", got, gotArgv, want, wantArgv)
	}
	env, _ := aliasOK(t, o, "add", "triage", "worker")
	var list []aliasEntry
	if err := json.Unmarshal(env.Result, &list); err != nil {
		t.Fatal(err)
	}
	if len(list) != 5 {
		t.Errorf("add result = %+v, want the resulting alias list", list)
	}
}

// R9/R8: rm disables a shipped alias, then adding it back with its shipped
// role deletes the file and re-enables the word.
func TestAliasAdd_ReenablesShippedAlias(t *testing.T) {
	f := newFake(t)
	f.agent("claude")
	o := f.opts()
	path := aliasPath(o.home)
	if r := runEnv(t, o, "alias", "rm", "quick"); r.exit != 0 || r.stderr != "" {
		t.Fatalf("rm quick: exit %d, stderr %q", r.exit, r.stderr)
	}
	if got, want := readFile(t, path), "aliases:\n  quick: null\n"; got != want {
		t.Fatalf("after rm quick, aliases.yaml = %q, want %q", got, want)
	}
	if err := runEnv(t, o, "alias", "add", "quick", "fast"); err.exit != 0 {
		t.Fatalf("add quick fast: exit %d, stderr %q", err.exit, err.stderr)
	}
	if exists(path) {
		t.Errorf("%s still exists", path)
	}
	want := runEnv(t, o, "start", "fast")
	wantArgv := f.read("argv")
	got := runEnv(t, o, "quick")
	gotArgv := f.read("argv")
	if got != want || gotArgv != wantArgv {
		t.Errorf("gig quick = %+v (argv %q), want gig start fast = %+v (argv %q)", got, gotArgv, want, wantArgv)
	}
}

// R8: every refusal exits 1, names the reason, and writes nothing.
func TestAliasAdd_Refusals(t *testing.T) {
	for _, tc := range []struct {
		args    []string
		message string
	}{
		{[]string{"who", "session"}, `"who" is a gig command and cannot be an alias`},
		{[]string{"context", "session"}, `"context" is a gig command and cannot be an alias`},
		{[]string{"hook", "session"}, `"hook" is a gig command and cannot be an alias`},
		{[]string{"hooks", "session"}, `"hooks" is a gig command and cannot be an alias`},
		{[]string{"events", "session"}, `"events" is a gig command and cannot be an alias`},
		{[]string{"review", "fast"}, `"review" is a role and cannot be an alias`},
		{[]string{"plan", "nope"}, `"nope" is not a known role (known: session, orchestrator, worker, review, fast)`},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			o := opts{home: t.TempDir()}
			args := append([]string{"alias", "add"}, tc.args...)
			assertNameError(t, runEnv(t, o, args...), 1, "", tc.message)
			assertNameError(t, runEnv(t, o, append(args, "--json")...), 1, "operational", tc.message)
			if exists(aliasPath(o.home)) {
				t.Error("a refused add must not write aliases.yaml")
			}
		})
	}
}

// R8: an invalid name is a usage error (exit 2).
func TestAliasAdd_InvalidNames(t *testing.T) {
	for _, args := range [][]string{
		{"alias", "add", "bad/name", "fast"},
		{"alias", "add", "plan", "bad/role"},
	} {
		r := runEnv(t, opts{}, args...)
		if r.exit != 2 || r.stdout != "" || !strings.Contains(r.stderr, "invalid") {
			t.Errorf("gig %v: exit %d, stdout %q, stderr %q; want a usage error", args, r.exit, r.stdout, r.stderr)
		}
	}
}

// R9: rm on a shipped alias writes null and the word stops expanding.
func TestAliasRm_DisablesShippedAlias(t *testing.T) {
	o := opts{home: t.TempDir()}
	r := runEnv(t, o, "alias", "rm", "think")
	path := aliasPath(o.home)
	if want := "removed alias \"think\"\n"; r.exit != 0 || r.stdout != want || r.stderr != "" {
		t.Fatalf("exit %d, stdout %q, stderr %q; want %q", r.exit, r.stdout, r.stderr, want)
	}
	if got, want := readFile(t, path), "aliases:\n  think: null\n"; got != want {
		t.Errorf("aliases.yaml = %q, want %q", got, want)
	}
	assertNameError(t, runEnv(t, o, "think"), 2, "", `unknown command "think" for "gig"`)
}

// R9: rm on a user-only alias removes the entry and deletes the file.
func TestAliasRm_UserAlias(t *testing.T) {
	o := opts{home: t.TempDir()}
	writeAliases(t, o.home, "aliases:\n  plan: orchestrator\n")
	if r := runEnv(t, o, "alias", "rm", "plan"); r.exit != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	if exists(aliasPath(o.home)) {
		t.Error("the empty file must be deleted")
	}
}

// R9: a name that is neither shipped nor a user entry is refused.
func TestAliasRm_NotAnAlias(t *testing.T) {
	assertNameError(t, runEnv(t, opts{}, "alias", "rm", "nope"), 1, "", `"nope" is not an alias`)
}

// R9: removing an already-disabled shipped alias changes nothing.
func TestAliasRm_AlreadyDisabled(t *testing.T) {
	home := t.TempDir()
	path := writeAliases(t, home, "aliases:\n  think: null\n")
	before := readFile(t, path)
	if r := runEnv(t, opts{home: home}, "alias", "rm", "think"); r.exit != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	if got := readFile(t, path); got != before {
		t.Errorf("file changed to %q", got)
	}
}

// R10: add and rm refuse to rewrite a file the reader skipped, leaving its
// bytes unchanged.
func TestAlias_RefusesToRewrite(t *testing.T) {
	for _, command := range [][]string{{"add", "plan", "orchestrator"}, {"rm", "quick"}} {
		t.Run(command[0], func(t *testing.T) {
			home := t.TempDir()
			const body = "colour: red\n"
			path := writeAliases(t, home, body)
			r := runEnv(t, opts{home: home}, append([]string{"alias"}, command...)...)
			if r.exit != 1 || r.stdout != "" ||
				!strings.HasPrefix(r.stderr, "gig: cannot update "+path+": ") ||
				!strings.HasSuffix(r.stderr, "; fix or remove the file first\n") {
				t.Errorf("exit %d, stdout %q, stderr %q; want the cannot-update refusal", r.exit, r.stdout, r.stderr)
			}
			if got := readFile(t, path); got != body {
				t.Errorf("file changed to %q", got)
			}
		})
	}
}

// R11: the group prints help, checks arity and is reserved for roles.
func TestAlias_CommandConventions(t *testing.T) {
	o := opts{home: t.TempDir()}
	if r := runEnv(t, o, "alias"); r.exit != 0 || r.stderr != "" || !strings.Contains(r.stdout, "Available Commands") {
		t.Errorf("gig alias: exit %d, stdout %q, stderr %q; want help", r.exit, r.stdout, r.stderr)
	}
	for _, args := range [][]string{
		{"alias", "ls", "extra"},
		{"alias", "add", "onlyone"},
		{"alias", "rm"},
	} {
		if r := runEnv(t, o, args...); r.exit != 2 {
			t.Errorf("gig %v: exit %d, stderr %q; want usage error 2", args, r.exit, r.stderr)
		}
	}
	assertNameError(t, runEnv(t, o, "role", "add", "alias", "--by", "fab"), 1, "",
		`"alias" is a gig command and cannot be registered as a role`)
}

// R11: with no $HOME, alias ls cannot locate the config; the shorthand still
// uses the shipped defaults.
func TestAlias_NoHome(t *testing.T) {
	o := opts{noHome: true}
	assertNameError(t, runEnv(t, o, "alias", "ls"), 1, "", "$HOME is not set; cannot locate config (~/.config/gig)")
	assertNameError(t, runEnv(t, o, "alias", "add", "plan", "orchestrator"), 1, "", "$HOME is not set; cannot locate config (~/.config/gig)")
	// The shorthand expands from the shipped defaults and start then reports
	// its own config error.
	want := runEnv(t, o, "start", "fast")
	if got := runEnv(t, o, "quick"); got != want {
		t.Errorf("gig quick = %+v, want gig start fast = %+v", got, want)
	}
}

// R8: concurrent adds each read-modify-write the same file; every successful
// add must survive. The writer serializes the whole operation across processes.
func TestAliasAdd_ConcurrentAddsAllSurvive(t *testing.T) {
	home := t.TempDir()
	o := opts{home: home}
	const count = 16
	procs := make([]*proc, count)
	for i := range procs {
		procs[i] = startEnv(t, o, "alias", "add", fmt.Sprintf("alias%02d", i), "session")
	}
	for i, p := range procs {
		if r := p.wait(); r.exit != 0 {
			t.Errorf("concurrent add %d: exit %d, stderr %q", i, r.exit, r.stderr)
		}
	}
	names := map[string]bool{}
	for _, e := range aliasList(t, o) {
		names[e.Name] = true
	}
	for i := 0; i < count; i++ {
		if name := fmt.Sprintf("alias%02d", i); !names[name] {
			t.Errorf("alias %q was lost by a concurrent add", name)
		}
	}
}

// A-022/R8: a no-op must do no filesystem work. Removing an already-disabled
// shipped alias in a read-only config root succeeds without taking the lock.
func TestAliasRm_AlreadyDisabledNeedsNoWrite(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	home := t.TempDir()
	root := filepath.Join(home, ".config", "gig")
	path := writeFile(t, filepath.Join(root, "aliases.yaml"), "aliases:\n  think: null\n")
	if err := os.Chmod(root, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(root, 0o755) })
	before := readFile(t, path)
	r := runEnv(t, opts{home: home}, "alias", "rm", "think")
	if r.exit != 0 || r.stderr != "" {
		t.Errorf("exit %d, stderr %q; want a silent success", r.exit, r.stderr)
	}
	if got := readFile(t, path); got != before {
		t.Errorf("file changed to %q, want %q", got, before)
	}
	if exists(filepath.Join(root, "aliases.yaml.lock")) {
		t.Error("a no-op rm created a lock file")
	}
}

// R8: adding a shipped alias with its shipped role changes nothing, so it
// creates no config root, lock or aliases file.
func TestAliasAdd_NoOpNeedsNoFiles(t *testing.T) {
	home := t.TempDir()
	r := runEnv(t, opts{home: home}, "alias", "add", "quick", "fast")
	if r.exit != 0 || r.stderr != "" {
		t.Errorf("exit %d, stderr %q; want a silent success", r.exit, r.stderr)
	}
	if exists(filepath.Join(home, ".config", "gig")) {
		t.Error("a no-op add created the config root")
	}
}

// R9/A-029: two concurrent removes of a user-only alias serialize on the lock;
// exactly one removes it and the other reports that it is not an alias.
func TestAliasRm_ConcurrentRemovalHasOneWinner(t *testing.T) {
	home := t.TempDir()
	writeAliases(t, home, "aliases:\n  study: session\n")
	lockPath := filepath.Join(home, ".config", "gig", "aliases.yaml.lock")
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		t.Fatal(err)
	}
	o := opts{home: home}
	procs := []*proc{
		startEnv(t, o, "alias", "rm", "study"),
		startEnv(t, o, "alias", "rm", "study"),
	}
	// Both processes pass their pre-lock checks while this test holds the lock.
	time.Sleep(300 * time.Millisecond)
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_UN); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()

	success, notAlias := 0, 0
	for _, p := range procs {
		switch r := p.wait(); {
		case r.exit == 0 && r.stderr == "":
			success++
		case r.exit == 1 && r.stderr == "gig: \"study\" is not an alias\n":
			notAlias++
		default:
			t.Errorf("concurrent rm = %+v, want exit 0 or the not-an-alias error", r)
		}
	}
	if success != 1 || notAlias != 1 {
		t.Errorf("got %d successes and %d not-an-alias errors, want exactly one each", success, notAlias)
	}
}
