package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestPresetWriteErrorField(t *testing.T) {
	m := newModelsEnv(t)
	writePreset(t, m.home, "from", "extends: claude\n")
	writePreset(t, m.home, "taken", "{}\n")
	repo := gitRepo(t)
	repoFile := writeFile(t, filepath.Join(repo, "gig.yaml"), "presets:\n  team: {extends: claude}\n")
	for _, tc := range []struct {
		name, stdin, field, message string
		args                        []string
		exit                        int
	}{
		{"bad name", "{}", "name", `invalid preset name "bad/name" (letters, digits, _ and -; at most 64 characters, not starting with -)`,
			[]string{"put", "bad/name"}, 2},
		{"shipped name", "", "name", "\"claude\" is a shipped preset and cannot be changed; run `gig preset cp claude <new>` to make an editable copy",
			[]string{"unset", "claude", "worker.cli"}, 1},
		{"shipped copy target", "", "name", `"codex" is a shipped preset name and cannot be used`,
			[]string{"cp", "claude", "codex"}, 1},
		{"existing move target", "", "name", `user preset "taken" already exists`,
			[]string{"mv", "from", "taken"}, 1},
		{"empty description", "", "description", `the value of "description" must not be empty (use unset to remove it)`,
			[]string{"set", "mine", "description", ""}, 2},
		{"empty copy description", "", "description", `the value of "description" must not be empty (use unset to remove it)`,
			[]string{"cp", "claude", "mine", "--description", ""}, 2},
		{"invalid parent", `{"extends":"bad/name"}`, "extends", `extends "bad/name" is not a valid preset name`,
			[]string{"put", "mine"}, 2},
		{"unknown parent", `{"extends":"ghost"}`, "extends", `extends unknown preset "ghost" (known: antigravity, claude, claude-codex-kimi, codex, from, mine, opencode-muse, pi-gemini, taken)`,
			[]string{"put", "mine"}, 1},
		{"repo parent", `{"extends":"team"}`, "extends", `preset "team" is defined only in ` + repoFile + `; user presets can extend only user or shipped presets`,
			[]string{"put", "mine"}, 1},
		{"cycle", `{"extends":"mine"}`, "extends", "extends cycle: mine -> mine",
			[]string{"put", "mine", "--check"}, 1},
		{"invalid role", `{"roles":{"bad/name":{"cli":"codex"}}}`, "roles.bad/name", `roles: "bad/name" is not a valid role name`,
			[]string{"put", "mine"}, 2},
		{"unknown role", `{"roles":{"ghost":{"cli":"codex"}}}`, "roles.ghost", `roles.ghost: "ghost" is not a known role (known: session, orchestrator, worker, review, fast)`,
			[]string{"put", "mine"}, 1},
		{"unknown CLI", `{"roles":{"review":{"cli":"ghost"}}}`, "roles.review.cli", `roles.review.cli: unknown CLI "ghost" (known: agy, claude, codex, copilot, kimi, opencode, pi)`,
			[]string{"put", "mine"}, 1},
		{"multiline model", `{"roles":{"review":{"model":"two\nlines"}}}`, "roles.review.model", "roles.review.model must be one line",
			[]string{"put", "mine"}, 2},
		{"long model", "", "roles.worker.model", "roles.worker.model is 129 characters; the limit is 128",
			[]string{"set", "mine", "worker.model", strings.Repeat("x", 129)}, 2},
		{"empty effort", "", "roles.review.effort", `the value of "review.effort" must not be empty (use unset to remove it)`,
			[]string{"set", "mine", "review.effort", ""}, 2},
		{"unknown effort", `{"roles":{"review":{"cli":"codex","effort":"bogus"}}}`, "roles.review.effort",
			`roles.review.effort: CLI "codex" does not offer effort "bogus" (offers: low, medium, high, xhigh)` + codexEffortHint,
			[]string{"put", "mine"}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := m.opts()
			o.dir, o.stdin = repo, tc.stdin
			assertPresetErrorField(t, o, tc.args, tc.exit, tc.message, tc.field)
		})
	}
}

func TestPresetWriteErrorWithoutField(t *testing.T) {
	m := newModelsEnv(t)
	o := m.opts()
	const unknown = `unknown preset "missing" (known: antigravity, claude, claude-codex-kimi, codex, opencode-muse, pi-gemini)`
	assertPresetErrorField(t, opts{noHome: true, path: m.tools}, []string{"show", "claude"}, 1,
		"$HOME is not set; cannot locate config (~/.config/gig)", "")
	assertPresetErrorField(t, o, []string{"show", "missing"}, 1, unknown, "")
	assertPresetErrorField(t, o, []string{"cp", "missing", "mine"}, 1, unknown, "")
	assertPresetErrorField(t, o, []string{"mv", "missing", "mine"}, 1, unknown, "")
	assertPresetErrorField(t, o, []string{"unset", "mine", "oops"}, 2,
		`invalid field "oops" (use description, extends or <role>.<cli|model|effort>)`, "")
	assertPresetErrorField(t, o, []string{"rm", "bad/name"}, 2,
		`invalid preset name "bad/name" (letters, digits, _ and -; at most 64 characters, not starting with -)`, "")
	o.stdin = "{"
	assertPresetErrorField(t, o, []string{"put", "mine", "--check"}, 2, "invalid preset JSON: unexpected EOF", "")
}

func TestPresetCp_EmptyDescriptionTakesPrecedence(t *testing.T) {
	m := newModelsEnv(t)
	o := m.opts()
	path := writePreset(t, m.home, "mine", mineBody)
	const message = `the value of "description" must not be empty (use unset to remove it)`
	for _, from := range []string{"claude", "missing"} {
		assertPresetErrorField(t, o, []string{"cp", from, "mine", "--description", ""}, 2, message, "description")
		if got := readFile(t, path); got != mineBody {
			t.Errorf("copy from %q changed mine.yaml to %q", from, got)
		}
	}
}

func assertPresetErrorField(t *testing.T, o opts, args []string, exit int, message, field string) {
	t.Helper()
	r := runEnv(t, o, append(append([]string{"preset"}, args...), "--json")...)
	code, actual := errorEnvelope(t, r)
	wantCode := "operational"
	if exit == 2 {
		wantCode = "usage"
	}
	if r.exit != exit || code != wantCode || actual != message || r.stderr != "gig: "+message+"\n" {
		t.Errorf("%v: exit %d, code %q, message %q, stderr %q; want exit %d, code %q, message %q",
			args, r.exit, code, actual, r.stderr, exit, wantCode, message)
	}
	var env struct{ Error map[string]string }
	if err := json.Unmarshal([]byte(r.stdout), &env); err != nil {
		t.Fatal(err)
	}
	if got, present := env.Error["field"]; got != field || present != (field != "") {
		t.Errorf("%v: error.field = %q (present: %v), want %q", args, got, present, field)
	}
}
