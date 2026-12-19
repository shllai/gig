package main

import (
	"reflect"
	"strings"
	"testing"
)

func TestWho_ResumeAppendsArgsAndKeepsTheCLIDefaults(t *testing.T) {
	env, r := whoJSON(t, opts{}, "worker", "--resume", "claude:"+claudeID)
	if r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	got := env.Result
	if got.CLI != "claude" || got.Chat != "claude:"+claudeID {
		t.Fatalf("cli/chat = %q/%q", got.CLI, got.Chat)
	}
	if got.Model != "sonnet" || got.Effort != "high" {
		t.Errorf("model/effort = %q/%q, want claude's worker defaults", got.Model, got.Effort)
	}
	wantTail := []string{"--resume", claudeID}
	if n := len(got.Command.Start); n < 2 || !reflect.DeepEqual(got.Command.Start[n-2:], wantTail) {
		t.Errorf("start = %v, want it to end with %v", got.Command.Start, wantTail)
	}
	for _, a := range got.Command.Run {
		if strings.Contains(a, "--resume") || a == claudeID {
			t.Errorf("run = %v; resume is a start-command fact", got.Command.Run)
		}
	}
}

func TestWho_ResumeDropsAPresetsModelWhenItNamesAnotherCLI(t *testing.T) {
	// claude-codex-kimi puts codex on worker; resuming a claude chat switches
	// the CLI, so that preset's model/effort must not carry over.
	env, r := whoJSON(t, opts{}, "worker", "--preset", "claude-codex-kimi", "--resume", "claude:"+claudeID)
	if r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	got := env.Result
	if got.CLI != "claude" || got.Model != "sonnet" {
		t.Errorf("cli/model = %q/%q, want claude's worker default sonnet (codex's model dropped)", got.CLI, got.Model)
	}
}

func TestWho_ForkAndResumeCapabilityErrors(t *testing.T) {
	home := t.TempDir()
	writeUserGemini(t, home)
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"fork without chat.fork", []string{"--fork", "kimi:" + kimiID}, "chat.fork"},
		{"resume without chat.resume", []string{"--resume", "gemini:" + geminiID}, "chat.resume"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := runEnv(t, opts{home: home}, append([]string{"who"}, append(tc.args, "--json")...)...)
			if r.exit != 1 || !strings.Contains(r.stderr, tc.want) {
				t.Errorf("exit %d, stderr %q; want exit 1 naming %s", r.exit, r.stderr, tc.want)
			}
		})
	}
}

func TestWho_ResumeFlagConflicts(t *testing.T) {
	for name, args := range map[string][]string{
		"resume and fork": {"--resume", "claude:" + claudeID, "--fork", "claude:" + claudeID},
		"with --all":      {"--all", "--resume", "claude:" + claudeID},
		"different --cli": {"--cli", "codex", "--resume", "claude:" + claudeID},
		"unknown cli":     {"--resume", "nope:" + claudeID},
		"malformed ref":   {"--resume", "nocolon"},
		"bad id":          {"--resume", "claude:../x"},
	} {
		t.Run(name, func(t *testing.T) {
			r := runEnv(t, opts{}, append([]string{"who"}, args...)...)
			if r.exit != 2 {
				t.Errorf("exit %d, stderr %q; want 2", r.exit, r.stderr)
			}
		})
	}
}

func TestWho_StartPrompt(t *testing.T) {
	env, _ := whoJSON(t, opts{}, "--cli", "claude")
	if env.Result.StartPrompt != "argument" {
		t.Errorf("claude start_prompt = %q, want argument", env.Result.StartPrompt)
	}
	env, _ = whoJSON(t, opts{}, "--cli", "kimi")
	if env.Result.StartPrompt != "" {
		t.Errorf("kimi start_prompt = %q, want absent", env.Result.StartPrompt)
	}
}

func TestWho_HumanShowsTheChatLine(t *testing.T) {
	r := runEnv(t, opts{}, "who", "worker", "--resume", "claude:"+claudeID)
	if r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	if !strings.Contains(r.stdout, "chat") || !strings.Contains(r.stdout, "claude:"+claudeID) {
		t.Errorf("human who output lacks the chat line:\n%s", r.stdout)
	}
}

func TestStart_ResumeExecsTheAppendedArgs(t *testing.T) {
	f := newFake(t)
	f.agent("codex")
	r := runEnv(t, f.opts(), "start", "--resume", "codex:"+codexID)
	_ = r
	argv := f.argv()
	if len(argv) < 2 || argv[len(argv)-2] != "resume" || argv[len(argv)-1] != codexID {
		t.Errorf("agent argv = %v, want codex's start ending in resume %s", argv, codexID)
	}
}
