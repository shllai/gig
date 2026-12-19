package events

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/sahil87/gig/internal/clis"
)

func TestBuildCommand_QuotingRoundTripsThroughSh(t *testing.T) {
	dir := t.TempDir()
	rec := filepath.Join(dir, "argv")
	script := filepath.Join(dir, "rec")
	body := "#!/bin/sh\n: > \"$1\"\nshift\nfor a in \"$@\"; do printf '%s\\0' \"$a\" >> \"$1\"; done\n"
	// The recording target must be the first argument; write it separately.
	body = "#!/bin/sh\nout=\"$1\"; shift\n: > \"$out\"\nfor a in \"$@\"; do printf '%s\\0' \"$a\" >> \"$out\"; done\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	argv := []string{script, rec, "a b", `'q'`, "$HOME", "`id`", `back\slash`, "&&", "*"}
	cmd := BuildCommand(argv, "hexokit", "")

	// Run the installed command the way a CLI would: through a shell.
	if out, err := exec.Command("/bin/sh", "-c", cmd).CombinedOutput(); err != nil {
		t.Fatalf("installed command failed: %v\n%s\ncommand: %s", err, out, cmd)
	}
	raw, err := os.ReadFile(rec)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00")
	want := argv[2:] // argv[0] is the script, argv[1] the recording target
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("command saw\n  %q\nwant\n  %q\ncommand: %s", got, want, cmd)
	}
}

func TestBuildCommand_ExitsZeroAndPrintsNothingOnFailure(t *testing.T) {
	cmd := BuildCommand([]string{"/bin/sh", "-c", "echo noisy; exit 3"}, "tool", "")
	// The installed entry appends its own never-fail tail on top of the argv.
	out, err := exec.Command("/bin/sh", "-c", cmd).CombinedOutput()
	if err != nil {
		t.Fatalf("installed command must exit 0: %v", err)
	}
	if len(out) != 0 {
		t.Errorf("installed command wrote %q, want nothing", out)
	}
}

func TestBuildCommand_ReplyPrintsOnlyTheReply(t *testing.T) {
	cmd := BuildCommand([]string{"/bin/sh", "-c", "echo noisy"}, "tool", "{}")
	out, err := exec.Command("/bin/sh", "-c", cmd).CombinedOutput()
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != "{}\n" {
		t.Errorf("reply output = %q, want {}\\n", out)
	}
}

func TestMarkedTool(t *testing.T) {
	owned := BuildCommand([]string{"xk", "agent", "hook"}, "hexokit", "")
	if got := MarkedTool(owned); got != "hexokit" {
		t.Errorf("MarkedTool(owned) = %q, want hexokit", got)
	}
	// A quoted argv element that itself ends with the mark is still inside the
	// body: the mark must be the single argument after it.
	inside := BuildCommand([]string{"echo", "gig-events:hexokit"}, "fab", "")
	if got := MarkedTool(inside); got != "fab" {
		t.Errorf("MarkedTool(inside) = %q, want fab (the body's own text must not shadow the real mark)", got)
	}
	for _, cmd := range []string{
		`/bin/sh -c 'echo gig-events:hexokit'`,         // mark inside the body, not $0
		`/bin/sh -c 'echo hi' other-mark`,              // bare word, no mark
		`/bin/sh -c 'true' extra gig-events:hexokit`,   // an extra argument between body and mark
		`/bin/sh -c 'true' gig-events:hexokit extra`,   // an extra argument after a valid mark
		`/bin/sh -c 'true' gig-events:bad name`,        // the suffix is not one valid tool name
		`sudo /bin/sh -c 'echo hi' gig-events:hexokit`, // prefix, not the whole command
	} {
		if got := MarkedTool(cmd); got != "" {
			t.Errorf("MarkedTool(%q) = %q, want none", cmd, got)
		}
	}
}

func TestBuildCommand_TheExitBuiltinCannotBypassTheTail(t *testing.T) {
	// A caller argv beginning with the shell's own exit builtin must not be able
	// to skip the success tail: the argv runs in a subshell.
	for _, reply := range []string{"", "{}"} {
		cmd := BuildCommand([]string{"exit", "7"}, "tool", reply)
		out, err := exec.Command("/bin/sh", "-c", cmd).CombinedOutput()
		if err != nil {
			t.Fatalf("reply %q: the installed entry must exit 0: %v", reply, err)
		}
		want := ""
		if reply != "" {
			want = reply + "\n"
		}
		if string(out) != want {
			t.Errorf("reply %q: output = %q, want %q", reply, out, want)
		}
	}
}

func TestValidTool_UsesTheRoleNameGrammar(t *testing.T) {
	valid := []string{"hexokit", "fab", "Bad_Name", "tool-2", strings.Repeat("a", 64)}
	invalid := []string{"", "-tool", ".tool", "tool name", strings.Repeat("a", 65)}
	for _, name := range valid {
		if !ValidTool(name) {
			t.Errorf("ValidTool(%q) = false, want true", name)
		}
	}
	for _, name := range invalid {
		if ValidTool(name) {
			t.Errorf("ValidTool(%q) = true, want false", name)
		}
	}
}

func testDef() *clis.Definition {
	return &clis.Definition{
		Name: "claude",
		Events: &clis.Events{
			Installer: &clis.EventInstaller{Reader: clis.InstallerNestedJSON},
			Path:      "~/.claude/settings.json",
			Moments: map[string][]clis.EventHook{
				clis.MomentSessionStart: {{Event: "SessionStart"}},
				clis.MomentTurnStart:    {{Event: "UserPromptSubmit"}},
			},
			Payload: &clis.EventPayload{ChatField: "session_id", MidTurnSources: []string{"compact"}},
		},
	}
}

func TestBuildEntries_SubstitutesPlaceholdersPerMoment(t *testing.T) {
	argv := []string{"hook", "--cli", "{cli}", "--chat", "{chat_field}", "--mid", "{mid_turn_sources}", "--idle", "{idle_field}", "{moment}"}
	entries := BuildEntries(testDef(), "hexokit", argv)
	if len(entries) != 2 {
		t.Fatalf("entries = %d, want 2", len(entries))
	}
	wantTurn := BuildCommand([]string{"hook", "--cli", "claude", "--chat", "session_id", "--mid", "compact", "--idle", "", "turn_start"}, "hexokit", "")
	if entries[1].Moment != clis.MomentTurnStart || entries[1].Command != wantTurn {
		t.Errorf("turn_start entry = %+v", entries[1])
	}
}

func TestValidateArgv(t *testing.T) {
	bad := [][]string{
		{},
		{""},
		{"ok", "{unknown}"},
		{"ok", "a\x01b"},
	}
	for _, argv := range bad {
		if err := ValidateArgv(argv); err == nil || !IsUsage(err) {
			t.Errorf("ValidateArgv(%q) = %v, want a usage error", argv, err)
		}
	}
	if err := ValidateArgv([]string{"ok", "{cli}", "{moment}"}); err != nil {
		t.Errorf("valid argv refused: %v", err)
	}
}

func TestBuildCommandWithEnv_SuppressesWhenSetAndRunsWhenUnset(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "ran")
	script := filepath.Join(dir, "hook")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho ran >> \"$1\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	cmd := BuildCommandWithEnv([]string{script, marker}, "hexokit", "", "GIG_HOOKS_DISABLED")
	if got := MarkedTool(cmd); got != "hexokit" {
		t.Fatalf("MarkedTool = %q, want hexokit", got)
	}

	// Suppressed when GIG_HOOKS_DISABLED=1.
	c1 := exec.Command("/bin/sh", "-c", cmd)
	c1.Env = append(os.Environ(), "GIG_HOOKS_DISABLED=1")
	if out, err := c1.CombinedOutput(); err != nil || len(out) != 0 {
		t.Fatalf("disabled run: err=%v out=%q", err, out)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("hook executed even though GIG_HOOKS_DISABLED=1")
	}

	// Executed when GIG_HOOKS_DISABLED is empty or unset.
	c2 := exec.Command("/bin/sh", "-c", cmd)
	c2.Env = append(os.Environ(), "GIG_HOOKS_DISABLED=")
	if out, err := c2.CombinedOutput(); err != nil || len(out) != 0 {
		t.Fatalf("enabled run: err=%v out=%q", err, out)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("hook did not execute when GIG_HOOKS_DISABLED was empty: %v", err)
	}

	// With reply: still prints reply and exits 0 even when suppressed.
	replyCmd := BuildCommandWithEnv([]string{script, marker}, "hexokit", "{}", "GIG_HOOKS_DISABLED")
	if got := MarkedTool(replyCmd); got != "hexokit" {
		t.Fatalf("MarkedTool(replyCmd) = %q, want hexokit", got)
	}
	c3 := exec.Command("/bin/sh", "-c", replyCmd)
	c3.Env = append(os.Environ(), "GIG_HOOKS_DISABLED=1")
	out, err := c3.CombinedOutput()
	if err != nil || string(out) != "{}\n" {
		t.Fatalf("disabled reply run: err=%v out=%q, want {}\n", err, out)
	}
}
