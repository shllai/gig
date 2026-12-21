package main

import (
	"fmt"
	"strings"
	"testing"
)

const sesionError = `unknown role "sesion"; did you mean "session"?`

func assertNameError(t *testing.T, r result, exit int, code, message string) {
	t.Helper()
	if r.exit != exit || r.stderr != "gig: "+message+"\n" {
		t.Errorf("exit %d, stderr %q; want exit %d, gig: %s", r.exit, r.stderr, exit, message)
	}
	if code != "" {
		if gotCode, gotMessage := errorEnvelope(t, r); gotCode != code || gotMessage != message {
			t.Errorf("envelope = (%q, %q), want (%q, %q)", gotCode, gotMessage, code, message)
		}
	} else if r.stdout != "" {
		t.Errorf("stdout = %q, want empty", r.stdout)
	}
}

func TestNearMissRoleRefused(t *testing.T) {
	for _, role := range []string{"sesion", "sessni"} {
		for _, command := range []string{"who", "start", "run"} {
			for _, format := range []string{"text", "json"} {
				t.Run(role+"/"+command+"/"+format, func(t *testing.T) {
					t.Parallel()
					f := newFake(t)
					f.agent("claude")
					h := newHookFixture(t)
					h.home = f.home
					h.answering("record", `{"preset":"claude","source":"test"}`)
					o := f.opts(h.opts().env...)
					o.stdinFile = openPipe(t)
					args := []string{command, role}
					code := ""
					if format == "json" {
						args = append(args, "--json")
						code = "usage"
					}
					r := runEnv(t, o, args...)
					f.wantNotRun()
					if h.ran("record") {
						t.Error("hook ran before the role was refused")
					}
					message := fmt.Sprintf(`unknown role %q; did you mean "session"?`, role)
					assertNameError(t, r, 2, code, message)
				})
			}
		}
	}
}

func TestNearMissRoleSkipsHooksAndPresetSelection(t *testing.T) {
	h := newHookFixture(t)
	h.answering("record", `{"preset":"claude-codex-kimi","source":"test"}`)
	assertNameError(t, runEnv(t, h.opts(), "who", "sesion"), 2, "", sesionError)
	if h.ran("record") {
		t.Error("hook ran before the role was refused")
	}
	assertNameError(t, runEnv(t, h.opts(), "who", "sesion", "--preset", "nope"), 2, "", sesionError)
}

func TestNearMissRoleReportsLoadingWarningsFirst(t *testing.T) {
	o := opts{home: t.TempDir()}
	path := writeRoles(t, o.home, "broken", "roles: [\n")
	r := runEnv(t, o, "who", "sesion")
	warning, failure, _ := strings.Cut(r.stderr, "\n")
	if r.exit != 2 || r.stdout != "" || !strings.HasPrefix(warning, "warning: skipping "+path+": ") || failure != "gig: "+sesionError+"\n" {
		t.Errorf("exit %d, stdout %q, stderr %q; want exit 2 and the loading warning before the role error", r.exit, r.stdout, r.stderr)
	}
}

func TestNearMissRoleIsCaseSensitive(t *testing.T) {
	assertNameError(t, run(t, "who", "Session"), 2, "", `unknown role "Session"; did you mean "session"?`)
}

func TestFarUnknownRolesResolveAsWorker(t *testing.T) {
	for _, name := range []string{"triage", "quibs"} {
		t.Run(name, func(t *testing.T) {
			env, r := whoJSON(t, opts{}, name)
			worker, _ := whoJSON(t, opts{}, "worker")
			want := worker.Result
			if got := env.Result; got.Role != name || got.Registered ||
				got.CLI != want.CLI || got.Model != want.Model || got.Effort != want.Effort {
				t.Errorf("result = %+v, want %s unregistered and resolved as worker", got, name)
			}
			warning := fmt.Sprintf("role %q is not registered; resolving it as a worker", name)
			if r.stderr != "warning: "+warning+"\n" || len(env.Warnings) != 1 || env.Warnings[0] != warning {
				t.Errorf("stderr = %q, warnings = %q; want %q", r.stderr, env.Warnings, warning)
			}
		})
	}
}

func TestNearMissRoleThreshold(t *testing.T) {
	assertNameError(t, run(t, "who", "fsat"), 2, "", `unknown role "fsat"; did you mean "fast"?`)
	assertNameError(t, run(t, "who", "workrs"), 2, "", `unknown role "workrs"; did you mean "worker"?`)
}

// Every shipped role is a candidate, the fifth included.
func TestNearMissRoleSuggestsOrchestrator(t *testing.T) {
	assertNameError(t, run(t, "who", "orchestrater"), 2, "", `unknown role "orchestrater"; did you mean "orchestrator"?`)
	if r := run(t, "who", "orchestrator"); r.exit != 0 || r.stderr != "" {
		t.Errorf("who orchestrator: exit %d, stderr %q", r.exit, r.stderr)
	}
}

func TestNearMissRoleUsesRegisteredNames(t *testing.T) {
	o := opts{home: t.TempDir()}
	roleOK(t, o, "add", "reviews", "--by", "t")
	env, r := whoJSON(t, o, "reviews")
	if env.Result.Role != "reviews" || !env.Result.Registered || r.stderr != "" || len(env.Warnings) != 0 {
		t.Errorf("got role %q, registered = %v, stderr = %q, warnings = %q; want registered reviews without warnings",
			env.Result.Role, env.Result.Registered, r.stderr, env.Warnings)
	}
	roleOK(t, o, "add", "triage", "--by", "t")
	assertNameError(t, runEnv(t, o, "who", "triag"), 2, "", `unknown role "triag"; did you mean "triage"?`)

	roleOK(t, o, "add", "aession", "--by", "t")
	assertNameError(t, runEnv(t, o, "who", "bession"), 2, "", `unknown role "bession"; did you mean "session"?`)
}

func TestCommandNameSuggestions(t *testing.T) {
	const wh = `unknown command "wh" for "gig"; did you mean "who"?`
	const session = `unknown command "sesion" for "gig"; did you mean "session"?`
	for _, tc := range []struct {
		args          []string
		code, message string
	}{
		{[]string{"wh"}, "", wh},
		{[]string{"wh", "--json"}, "usage", wh},
		{[]string{"wh", "--cli", "x"}, "", wh},
		{[]string{"bogus"}, "", `unknown command "bogus" for "gig"`},
		{[]string{"sesion"}, "", session},
		{[]string{"sesion", "--json"}, "usage", session},
		{[]string{"help-dum"}, "", `unknown command "help-dum" for "gig"`},
		{[]string{"hlep"}, "", `unknown command "hlep" for "gig"; did you mean "help"?`},
		{[]string{"completino"}, "", `unknown command "completino" for "gig"; did you mean "completion"?`},
		{[]string{"completni"}, "", `unknown command "completni" for "gig"; did you mean "completion"?`},
		{[]string{"preset", "shwo"}, "", `unknown command "shwo" for "gig preset"`},
		{[]string{"context", "lst"}, "", `unknown command "lst" for "gig context"`},
		{[]string{"hook", "lst"}, "", `unknown command "lst" for "gig context"`},
		{[]string{"hooks", "lst"}, "", `unknown command "lst" for "gig hooks"`},
		{[]string{"events", "lst"}, "", `unknown command "lst" for "gig hooks"`},
		{[]string{"role", "lss"}, "", `unknown command "lss" for "gig role"`},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			assertNameError(t, run(t, tc.args...), 2, tc.code, tc.message)
		})
	}
}

func TestPresetNameSuggestions(t *testing.T) {
	const near = `unknown preset "claude-codex-kim"; did you mean "claude-codex-kimi"? (known: antigravity, claude, claude-codex-kimi, codex, opencode-muse, pi-gemini)`
	for _, tc := range []struct {
		args          []string
		code, message string
	}{
		{[]string{"who", "--preset", "claude-codex-kim"}, "", near},
		{[]string{"who", "--preset", "claude-coxd-kimi"}, "", `unknown preset "claude-coxd-kimi"; did you mean "claude-codex-kimi"? (known: antigravity, claude, claude-codex-kimi, codex, opencode-muse, pi-gemini)`},
		{[]string{"who", "--all", "--preset", "claude-codex-kim"}, "", near},
		{[]string{"preset", "show", "claude-codex-kim"}, "", near},
		{[]string{"who", "--preset", "claude-codex-kim", "--json"}, "operational", near},
		{[]string{"who", "--preset", "nope"}, "", `unknown preset "nope" (known: antigravity, claude, claude-codex-kimi, codex, opencode-muse, pi-gemini)`},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			assertNameError(t, run(t, tc.args...), 1, tc.code, tc.message)
		})
	}

	t.Run("user preset", func(t *testing.T) {
		o := opts{home: t.TempDir()}
		writePreset(t, o.home, "fable-codex-kimi", "extends: claude-codex-kimi\n")
		r := runEnv(t, o, "who", "--preset", "fable-codex-kim")
		assertNameError(t, r, 1, "", `unknown preset "fable-codex-kim"; did you mean "fable-codex-kimi"? (known: antigravity, claude, claude-codex-kimi, codex, fable-codex-kimi, opencode-muse, pi-gemini)`)
	})
}
