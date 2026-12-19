package main

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// shippedRoles is the roster's order for the roles gig ships.
var shippedRoles = []string{"session", "orchestrator", "worker", "review", "fast"}

func TestRoster_HumanTable(t *testing.T) {
	const want = "ROLE                        CLI      MODEL    EFFORT   PRESET   SOURCE\n" +
		"session (research, think)   claude   opus     high     claude   built-in\n" +
		"orchestrator                claude   sonnet   medium   claude   built-in\n" +
		"worker                      claude   sonnet   high     claude   built-in\n" +
		"review                      claude   opus     high     claude   built-in\n" +
		"fast (quick)                claude   sonnet   medium   claude   built-in\n"
	r := runEnv(t, opts{}, "who", "--all")
	if r.exit != 0 || r.stderr != "" || r.stdout != want {
		t.Errorf("exit %d, stderr %q, stdout:\n%s\nwant:\n%s", r.exit, r.stderr, r.stdout, want)
	}
}

func TestRoster_RepoPathWithNewlineKeepsOneLinePerRole(t *testing.T) {
	dir := filepath.Join(gitRepo(t), "line\nbreak")
	path := writeFile(t, filepath.Join(dir, "gig.yaml"), "preset: codex\n")
	r := runEnv(t, opts{dir: dir}, "who", "--all")
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	lines := strings.Split(strings.TrimSuffix(r.stdout, "\n"), "\n")
	if len(lines) != 1+len(shippedRoles) {
		t.Fatalf("got %d lines, want a header and one line per shipped role: %q", len(lines), r.stdout)
	}
	wantSource := "repo " + strings.ReplaceAll(path, "\n", `\n`)
	for _, line := range lines[1:] {
		if !strings.HasSuffix(line, wantSource) {
			t.Errorf("row %q does not end in source %q", line, wantSource)
		}
	}
}

func TestRoster_RegisteredRolesFollowShippedRoles(t *testing.T) {
	o := opts{home: t.TempDir(), dir: t.TempDir()}
	for _, role := range []string{"zeta", "alpha"} {
		if r := runEnv(t, o, "role", "add", role, "--by", "t"); r.exit != 0 {
			t.Fatalf("register %s: exit %d, stderr %q", role, r.exit, r.stderr)
		}
	}
	rows := rosterRows(t, runEnv(t, o, "who", "--all"))
	var names []string
	for _, row := range rows {
		names = append(names, row[0])
	}
	want := append(append([]string{}, shippedRoles...), "alpha", "zeta")
	if !reflect.DeepEqual(names, want) {
		t.Errorf("roles = %v, want %v", names, want)
	}
}

func TestRoster_ExplicitPresetSkipsHooks(t *testing.T) {
	h := newHookFixture(t)
	h.answering("context", `{"preset":"codex"}`)
	rows := rosterRows(t, runEnv(t, h.opts(), "who", "--all", "--preset", "claude-codex-kimi"))
	wantCLI := []string{"claude", "claude", "codex", "codex", "kimi"}
	if len(rows) != len(wantCLI) {
		t.Fatalf("rows = %q, want one per shipped role", rows)
	}
	for i, row := range rows {
		if row[1] != wantCLI[i] || row[4] != "claude-codex-kimi" || row[5] != "--preset" {
			t.Errorf("row = %q, want CLI %q, preset claude-codex-kimi, source --preset", row, wantCLI[i])
		}
	}
	if h.ran("context") {
		t.Error("hook ran despite --preset")
	}
}

func TestRoster_EmptyPresetMatchesLookupWithoutPreset(t *testing.T) {
	h := newHookFixture(t)
	h.register("context", h.script("context", `
printf 'run\n' >> "$rec/runs"
printf '%s\n' '{"preset":"codex"}'`))
	without := runEnv(t, h.opts(), "who", "--all")
	if without.exit != 0 || without.stderr != "" || !strings.Contains(without.stdout, "hook context") {
		t.Fatalf("without preset: exit %d, stdout %q, stderr %q", without.exit, without.stdout, without.stderr)
	}
	if runs := strings.Count(h.recorded("runs"), "run\n"); runs != len(shippedRoles) {
		t.Fatalf("without preset: got %d hook runs, want one per shipped role", runs)
	}

	empty := runEnv(t, h.opts(), "who", "--all", "--preset=")
	if empty != without {
		t.Errorf("empty preset: got %+v, want %+v", empty, without)
	}
	if runs := strings.Count(h.recorded("runs"), "run\n"); runs != 2*len(shippedRoles) {
		t.Errorf("after an empty preset lookup: got %d cumulative hook runs, want two per shipped role", runs)
	}

	single, _ := h.who("review", "--preset=")
	if single.Result.Preset != "codex" {
		t.Errorf("single lookup selected %q, want codex from the hook", single.Result.Preset)
	}
	if runs := strings.Count(h.recorded("runs"), "run\n"); runs != 2*len(shippedRoles)+1 {
		t.Errorf("after a single lookup: got %d cumulative hook runs, want one more", runs)
	}
}

func TestRoster_EmptyModelAndEffortAreDashes(t *testing.T) {
	rows := rosterRows(t, runEnv(t, opts{}, "who", "--all", "--preset", "claude-codex-kimi"))
	if len(rows) != len(shippedRoles) {
		t.Fatalf("rows = %q, want one per shipped role", rows)
	}
	if row := rows[4]; row[1] != "kimi" || row[2] != "-" || row[3] != "-" {
		t.Errorf("row = %q, want kimi with dashes for model and effort", row)
	}
}

func TestRoster_AsksHookOncePerRoleInOrder(t *testing.T) {
	h := newHookFixture(t)
	h.register("context", h.script("context", `
request=$(cat "$rec/stdin-context")
printf '%s\n' "$request" >> "$rec/requests"
case "$request" in
  *'"role":"review"'*) printf '%s\n' '{"preset":"codex","source":"review context"}' ;;
  *) printf '%s\n' '{"preset":"claude-codex-kimi","source":"default context"}' ;;
esac`))
	rows := rosterRows(t, runEnv(t, h.opts(), "who", "--all"))
	roles := shippedRoles
	requests := strings.Split(strings.TrimSuffix(h.recorded("requests"), "\n"), "\n")
	if len(rows) != len(roles) || len(requests) != len(roles) {
		t.Fatalf("got %d rows and %d hook runs, want %d each", len(rows), len(requests), len(roles))
	}
	for i, role := range roles {
		var request struct{ Role string }
		if err := json.Unmarshal([]byte(requests[i]), &request); err != nil {
			t.Fatalf("invalid hook request %q: %v", requests[i], err)
		}
		if request.Role != role {
			t.Errorf("hook request %d: role = %q, want %q", i, request.Role, role)
		}
		preset, source := "claude-codex-kimi", "hook context (default context)"
		if role == "review" {
			preset, source = "codex", "hook context (review context)"
		}
		row := rows[i]
		if row[0] != role || row[4] != preset || row[5] != source {
			t.Errorf("row = %q, want role %q, preset %q, source %q", row, role, preset, source)
		}
	}
}

func TestRoster_RejectsSingleRoleArguments(t *testing.T) {
	for _, conflict := range [][]string{
		{"review"}, {"--cli", "codex"}, {"--model", "m"}, {"--effort", "low"}, {"--cli", ""},
		{"-c", "codex"}, {"-m", "m"}, {"-e", "low"},
	} {
		t.Run(strings.Join(conflict, " "), func(t *testing.T) {
			args := append([]string{"who", "--all"}, conflict...)
			const message = "--all cannot be combined with a role, --cli, --model, --effort, --approval, --resume or --fork"
			assertNameError(t, run(t, args...), 2, "", message)
			assertNameError(t, run(t, append(args, "--json")...), 2, "usage", message)
		})
	}
}

func TestRoster_ShortPreset(t *testing.T) {
	rows := rosterRows(t, run(t, "who", "--all", "-p", "claude-codex-kimi"))
	for _, row := range rows {
		if row[4] != "claude-codex-kimi" || row[5] != "--preset" {
			t.Errorf("row = %q, want preset claude-codex-kimi and source --preset", row)
		}
	}
}

func TestRoster_EmptyAttachedShortPreset(t *testing.T) {
	f := newFake(t)
	want := runEnv(t, f.opts(), "who", "--all", "--preset=")
	if want.exit != 0 || want.stdout == "" || want.stderr != "" {
		t.Fatalf("long preset flag = %+v, want a successful roster", want)
	}
	if got := runEnv(t, f.opts(), "who", "--all", "-p="); got != want {
		t.Errorf("short preset flag = %+v, long preset flag = %+v", got, want)
	}
}

func TestRoster_JSONMatchesSingleRoleLookups(t *testing.T) {
	for _, preset := range []string{"", "antigravity", "claude-codex-kimi", "pi-gemini", "opencode-muse"} {
		name := preset
		if name == "" {
			name = "default"
		}
		t.Run(name, func(t *testing.T) {
			o := opts{home: t.TempDir(), dir: t.TempDir()}
			flags := []string{"--json"}
			if preset != "" {
				flags = append(flags, "--preset", preset)
			}
			env := rosterJSON(t, o, append([]string{"who", "--all"}, flags...)...)
			if _, ok := env["sources"]; ok {
				t.Error("roster envelope has top-level sources")
			}
			if !reflect.DeepEqual(env["warnings"], []any{}) {
				t.Errorf("warnings = %#v, want empty array", env["warnings"])
			}
			roles := shippedRoles
			entries, ok := env["result"].([]any)
			if !ok || len(entries) != len(roles) {
				t.Fatalf("result = %#v, want one entry per role", env["result"])
			}
			for i, role := range roles {
				entry, ok := entries[i].(map[string]any)
				if !ok || entry["role"] != role {
					t.Fatalf("entry %d = %#v, want role %q", i, entries[i], role)
				}
				single := rosterJSON(t, o, append([]string{"who", role}, flags...)...)
				sources, ok := entry["sources"].([]any)
				if !ok || !reflect.DeepEqual(sources, single["sources"]) {
					t.Errorf("%s sources = %#v, want %#v", role, entry["sources"], single["sources"])
				}
				delete(entry, "sources")
				if !reflect.DeepEqual(entry, single["result"]) {
					t.Errorf("%s decision = %#v, want %#v", role, entry, single["result"])
				}
			}
		})
	}
}

func rosterJSON(t *testing.T, o opts, args ...string) map[string]any {
	t.Helper()
	r := runEnv(t, o, args...)
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("gig %v: exit %d, stderr %q", args, r.exit, r.stderr)
	}
	var env map[string]any
	if err := json.Unmarshal([]byte(r.stdout), &env); err != nil {
		t.Fatalf("gig %v: invalid JSON %q: %v", args, r.stdout, err)
	}
	if env["schema"] != float64(1) {
		t.Errorf("gig %v: schema = %v, want 1", args, env["schema"])
	}
	return env
}

func TestRoster_WarningsAppearOnceInFirstSeenOrder(t *testing.T) {
	o := opts{home: t.TempDir(), dir: t.TempDir()}
	path := writePreset(t, o.home, "broken", "roles: [unclosed\n")
	r := runEnv(t, o, "who", "--all", "--json")
	var env struct{ Warnings []string }
	if r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	if err := json.Unmarshal([]byte(r.stdout), &env); err != nil {
		t.Fatal(err)
	}
	if len(env.Warnings) != 1 || !strings.Contains(env.Warnings[0], path) || r.stderr != "warning: "+env.Warnings[0]+"\n" {
		t.Fatalf("warnings = %q, stderr = %q; want one warning naming %s in both", env.Warnings, r.stderr, path)
	}

	// Every role also sees the undefined preset in config.yaml.
	writeConfig(t, o.home, "preset: missing\n")
	const skipped = `config.yaml names preset "missing", which is not defined; skipped`
	want := append(env.Warnings, skipped)
	r = runEnv(t, o, "who", "--all", "--json")
	if r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	env.Warnings = nil
	if err := json.Unmarshal([]byte(r.stdout), &env); err != nil {
		t.Fatal(err)
	}
	wantStderr := "warning: " + strings.Join(want, "\nwarning: ") + "\n"
	if !reflect.DeepEqual(env.Warnings, want) || r.stderr != wantStderr {
		t.Errorf("warnings = %q, stderr = %q; want %q once in both", env.Warnings, r.stderr, want)
	}
}

func TestRoster_UndefinedPresetReportsLookupError(t *testing.T) {
	o := opts{home: t.TempDir(), dir: t.TempDir()}
	single := runEnv(t, o, "who", "review", "--preset", "nope")
	if single.exit != 1 || !strings.Contains(single.stderr, `unknown preset "nope"`) {
		t.Fatalf("single lookup: exit %d, stderr %q", single.exit, single.stderr)
	}
	r := runEnv(t, o, "who", "--all", "--preset", "nope")
	if r.exit != 1 || r.stdout != "" || r.stderr != single.stderr {
		t.Errorf("exit %d, stdout %q, stderr %q; want exit 1, empty stdout, stderr %q", r.exit, r.stdout, r.stderr, single.stderr)
	}
	r = runEnv(t, o, "who", "--all", "--preset", "nope", "--json")
	code, message := errorEnvelope(t, r)
	if r.exit != 1 || code != "operational" || r.stderr != single.stderr || "gig: "+message+"\n" != single.stderr {
		t.Errorf("exit %d, code %q, message %q, stderr %q", r.exit, code, message, r.stderr)
	}
}

func TestRoster_DoesNotPrintPartialTableOnFailure(t *testing.T) {
	o := opts{home: t.TempDir(), dir: t.TempDir()}
	writePreset(t, o.home, "bad-review", "roles:\n  review: {cli: missing}\n")
	single := runEnv(t, o, "who", "review", "--preset", "bad-review")
	if single.exit != 1 || !strings.Contains(single.stderr, `unknown CLI "missing"`) {
		t.Fatalf("single lookup: exit %d, stderr %q", single.exit, single.stderr)
	}
	r := runEnv(t, o, "who", "--all", "--preset", "bad-review")
	if r.exit != 1 || r.stdout != "" || r.stderr != single.stderr {
		t.Errorf("exit %d, stdout %q, stderr %q; want exit 1, empty stdout, stderr %q", r.exit, r.stdout, r.stderr, single.stderr)
	}
}

const wantBareRosterHint = "gig <role> or an alias starts one; gig preset use <name> changes the default; gig -h lists commands\n"

func TestBareGig_PrintsRosterAndHint(t *testing.T) {
	o := opts{home: t.TempDir(), dir: t.TempDir()}
	roster := runEnv(t, o, "who", "--all")
	if roster.exit != 0 || roster.stderr != "" {
		t.Errorf("who --all: exit %d, stderr %q", roster.exit, roster.stderr)
	}
	bare := runEnv(t, o)
	if bare.exit != 0 || bare.stdout != roster.stdout || bare.stderr != wantBareRosterHint {
		t.Errorf("bare gig: exit %d, stderr %q, stdout:\n%s\nwant roster:\n%s", bare.exit, bare.stderr, bare.stdout, roster.stdout)
	}
}

func TestBareGig_HelpAndRootFlagErrors(t *testing.T) {
	for _, arg := range []string{"-h", "--help", "help"} {
		r := runEnv(t, opts{}, arg)
		if r.exit != 0 || r.stderr != "" || !strings.Contains(r.stdout, "Available Commands") {
			t.Errorf("gig %s: exit %d, stdout %q, stderr %q; want help", arg, r.exit, r.stdout, r.stderr)
		}
	}
	for _, args := range [][]string{{"--json"}, {"--preset", "claude"}} {
		r := runEnv(t, opts{}, args...)
		if r.exit != 2 || !strings.Contains(r.stderr, "unknown flag: "+args[0]) {
			t.Errorf("gig %v: exit %d, stderr %q; want usage error", args, r.exit, r.stderr)
		}
	}
}

func TestBareGig_NoHomeFailsWithoutHint(t *testing.T) {
	o := opts{noHome: true}
	roster := runEnv(t, o, "who", "--all")
	bare := runEnv(t, o)
	if bare.exit != 1 || bare.stdout != "" || !strings.Contains(bare.stderr, "$HOME is not set") || strings.Contains(bare.stderr, wantBareRosterHint) || bare.stderr != roster.stderr {
		t.Errorf("bare gig: exit %d, stdout %q, stderr %q; want exit 1 and the roster error %q", bare.exit, bare.stdout, bare.stderr, roster.stderr)
	}
}

// rosterRows extracts the cells from a successful human roster. The source
// label can contain spaces and the ROLE cell may carry its aliases in
// parentheses; the alias list is dropped so callers see the bare role.
func rosterRows(t *testing.T, r result) [][]string {
	t.Helper()
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q, stdout %q", r.exit, r.stderr, r.stdout)
	}
	lines := strings.Split(strings.TrimSuffix(r.stdout, "\n"), "\n")
	var rows [][]string
	for _, line := range lines[1:] {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			t.Fatalf("empty roster line")
		}
		role, rest := fields[0], fields[1:]
		if len(rest) > 0 && strings.HasPrefix(rest[0], "(") {
			for len(rest) > 0 {
				part := rest[0]
				rest = rest[1:]
				if strings.HasSuffix(part, ")") {
					break
				}
			}
		}
		if len(rest) < 5 {
			t.Fatalf("expected six columns in %q", line)
		}
		rows = append(rows, append(append([]string{role}, rest[:4]...), strings.Join(rest[4:], " ")))
	}
	return rows
}

// R13: the human roster shows each role's effective aliases in parentheses,
// sorted, while the JSON envelope keeps the bare role names.
func TestRoster_HumanRoleCellShowsAliases(t *testing.T) {
	home := t.TempDir()
	writeAliases(t, home, "aliases:\n  plan: worker\n")
	r := runEnv(t, opts{home: home}, "who", "--all")
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	lines := strings.Split(strings.TrimSuffix(r.stdout, "\n"), "\n")
	want := map[string]string{
		"session":      "session (research, think)",
		"orchestrator": "orchestrator",
		"worker":       "worker (plan)",
		"review":       "review",
		"fast":         "fast (quick)",
	}
	for _, line := range lines[1:] {
		role := strings.Fields(line)[0]
		if !strings.HasPrefix(strings.TrimSpace(line), want[role]) || !strings.HasPrefix(strings.TrimSpace(line), want[role]+" ") {
			t.Errorf("row %q does not start with the ROLE cell %q", line, want[role])
		}
	}
	env := rosterJSON(t, opts{home: home}, "who", "--all", "--json")
	for _, e := range env["result"].([]any) {
		role := e.(map[string]any)["role"]
		if strings.Contains(role.(string), "(") {
			t.Errorf("JSON role = %q, want the bare role name", role)
		}
	}
}
