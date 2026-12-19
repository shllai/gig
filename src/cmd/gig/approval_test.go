package main

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func TestApproval_WhoJSONAllShippedDefaults(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "myproj")
	mkdir(t, dir)
	want := map[string]struct {
		canApproval []string
		start       []string
		run         []string
	}{
		"claude": {
			canApproval: []string{"bypass", "ask", "plan"},
			start:       []string{"claude", "--permission-mode", "bypassPermissions", "-n", "myproj", "--model", "sonnet", "--effort", "high"},
			run:         []string{"claude", "-p", "--permission-mode", "bypassPermissions", "--model", "sonnet", "--effort", "high"},
		},
		"codex": {
			canApproval: []string{"bypass", "ask"},
			start:       []string{"codex", "--dangerously-bypass-approvals-and-sandbox", "-m", "gpt-6.3-astra", "-c", "model_reasoning_effort=high"},
			run:         []string{"codex", "exec", "--dangerously-bypass-approvals-and-sandbox", "-m", "gpt-6.3-astra", "-c", "model_reasoning_effort=high"},
		},
		"pi": {
			canApproval: []string{"bypass"},
			start:       []string{"pi", "--thinking", "high"},
			run:         []string{"pi", "-p", "--thinking", "high"},
		},
		"agy": {
			canApproval: []string{"bypass", "ask", "plan"},
			start:       []string{"agy", "--dangerously-skip-permissions", "--model", "gemini-4-carbon", "--effort", "high"},
			run:         []string{"agy", "--dangerously-skip-permissions", "--print-timeout", "120m", "--model", "gemini-4-carbon", "--effort", "high"},
		},
		"copilot": {
			canApproval: []string{"bypass", "ask", "plan"},
			start:       []string{"copilot", "--yolo", "--reasoning-effort", "high"},
			run:         []string{"copilot", "--yolo", "-s", "--reasoning-effort", "high"},
		},
		"opencode": {
			canApproval: []string{"bypass", "ask"},
			start:       []string{"opencode", "--auto"},
			run:         []string{"opencode", "run", "--auto"},
		},
		"kimi": {
			canApproval: []string{"bypass", "ask", "plan"},
			start:       []string{"kimi", "--auto"},
			run:         []string{"kimi"},
		},
	}
	for cli, w := range want {
		t.Run(cli, func(t *testing.T) {
			args := []string{"worker", "--cli", cli}
			if cli == "pi" || cli == "copilot" {
				args = append(args, "--effort", "high")
			}
			env, _ := whoJSON(t, opts{dir: dir}, args...)
			if env.Result.Approval != "bypass" {
				t.Errorf("result.approval = %q, want bypass", env.Result.Approval)
			}
			if !reflect.DeepEqual(env.Result.Can.Approval, w.canApproval) {
				t.Errorf("can.approval = %v, want %v", env.Result.Can.Approval, w.canApproval)
			}
			if !reflect.DeepEqual(env.Result.Command.Start, w.start) {
				t.Errorf("start = %v, want %v", env.Result.Command.Start, w.start)
			}
			if !reflect.DeepEqual(env.Result.Command.Run, w.run) {
				t.Errorf("run = %v, want %v", env.Result.Command.Run, w.run)
			}
		})
	}
}

func TestApproval_WhoAskAndPlan(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "proj")
	mkdir(t, dir)

	cases := []struct {
		cli, mode string
		start     []string
		run       []string
	}{
		{
			cli: "claude", mode: "ask",
			start: []string{"claude", "-n", "proj", "--model", "sonnet", "--effort", "high"},
			run:   []string{"claude", "-p", "--model", "sonnet", "--effort", "high"},
		},
		{
			cli: "claude", mode: "plan",
			start: []string{"claude", "--permission-mode", "plan", "-n", "proj", "--model", "sonnet", "--effort", "high"},
			run:   []string{"claude", "-p", "--permission-mode", "plan", "--model", "sonnet", "--effort", "high"},
		},
		{
			cli: "agy", mode: "plan",
			start: []string{"agy", "--mode", "plan", "--model", "gemini-4-carbon", "--effort", "high"},
			run:   []string{"agy", "--mode", "plan", "--print-timeout", "120m", "--model", "gemini-4-carbon", "--effort", "high"},
		},
		{
			cli: "copilot", mode: "plan",
			start: []string{"copilot", "--plan"},
			run:   []string{"copilot", "--plan", "-s"},
		},
		{
			cli: "kimi", mode: "ask",
			start: []string{"kimi"},
			run:   []string{"kimi"},
		},
		{
			cli: "kimi", mode: "plan",
			start: []string{"kimi", "--plan"},
			run:   []string{"kimi"},
		},
		{
			cli: "codex", mode: "ask",
			start: []string{"codex", "-m", "gpt-6.3-astra", "-c", "model_reasoning_effort=high"},
			run:   []string{"codex", "exec", "-m", "gpt-6.3-astra", "-c", "model_reasoning_effort=high"},
		},
		{
			cli: "opencode", mode: "ask",
			start: []string{"opencode"},
			run:   []string{"opencode", "run"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.cli+"_"+tc.mode, func(t *testing.T) {
			env, _ := whoJSON(t, opts{dir: dir}, "worker", "--cli", tc.cli, "--approval", tc.mode)
			if env.Result.Approval != tc.mode {
				t.Errorf("result.approval = %q, want %q", env.Result.Approval, tc.mode)
			}
			if !reflect.DeepEqual(env.Result.Command.Start, tc.start) {
				t.Errorf("start = %v, want %v", env.Result.Command.Start, tc.start)
			}
			if !reflect.DeepEqual(env.Result.Command.Run, tc.run) {
				t.Errorf("run = %v, want %v", env.Result.Command.Run, tc.run)
			}
			if got := src(t, env, 0).Set["approval"]; got != tc.mode {
				t.Errorf("flag source approval = %q, want %q", got, tc.mode)
			}
		})
	}
}

func TestApproval_Errors(t *testing.T) {
	// Unsupported mode on CLI exits 1 naming CLI and supported modes.
	for _, tc := range []struct {
		cli, mode, supported string
	}{
		{"codex", "plan", "bypass, ask"},
		{"opencode", "plan", "bypass, ask"},
		{"pi", "ask", "bypass"},
		{"pi", "plan", "bypass"},
	} {
		t.Run("unsupported_"+tc.cli+"_"+tc.mode, func(t *testing.T) {
			r := runEnv(t, opts{}, "who", "--cli", tc.cli, "--approval", tc.mode)
			if r.exit != 1 || r.stdout != "" {
				t.Fatalf("exit %d, stdout %q", r.exit, r.stdout)
			}
			if !strings.Contains(r.stderr, tc.cli) || !strings.Contains(r.stderr, tc.supported) {
				t.Errorf("stderr = %q, want CLI %q and supported %q", r.stderr, tc.cli, tc.supported)
			}
			rj := runEnv(t, opts{}, "who", "--cli", tc.cli, "--approval", tc.mode, "--json")
			code, msg := errorEnvelope(t, rj)
			if rj.exit != 1 || code != "operational" || !strings.Contains(msg, tc.supported) {
				t.Errorf("json err: exit %d code %q msg %q", rj.exit, code, msg)
			}
		})
	}

	// Unknown mode exits 2 even without HOME.
	for _, cmd := range []string{"who", "start", "run"} {
		t.Run("unknown_mode_"+cmd, func(t *testing.T) {
			r := runEnv(t, opts{noHome: true}, cmd, "--approval", "yolo")
			if r.exit != 2 || r.stdout != "" || !strings.Contains(r.stderr, "bypass, ask, plan") {
				t.Errorf("exit %d, stdout %q, stderr %q", r.exit, r.stdout, r.stderr)
			}
			rj := runEnv(t, opts{noHome: true}, cmd, "--approval", "yolo", "--json")
			code, msg := errorEnvelope(t, rj)
			if rj.exit != 2 || code != "usage" || !strings.Contains(msg, "bypass, ask, plan") {
				t.Errorf("json: exit %d code %q msg %q", rj.exit, code, msg)
			}
		})
	}

	// --all + --approval exits 2.
	r := runEnv(t, opts{}, "who", "--all", "--approval", "ask")
	if r.exit != 2 || !strings.Contains(r.stderr, "--approval") {
		t.Errorf("who --all --approval: exit %d, stderr %q", r.exit, r.stderr)
	}
}

func TestApproval_HumanWhoLayout(t *testing.T) {
	r := runEnv(t, opts{}, "who", "worker", "--approval", "ask")
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	if !regexp.MustCompile(`(?m)^approval {2,}ask {2,}--approval$`).MatchString(r.stdout) {
		t.Errorf("human who output missing approval row:\n%s", r.stdout)
	}
}

func TestApproval_StartRunAndShorthandLaunch(t *testing.T) {
	t.Run("start --approval ask", func(t *testing.T) {
		f := newFake(t)
		f.agent("claude")
		dir := filepath.Join(t.TempDir(), "proj")
		mkdir(t, dir)
		o := f.opts()
		o.dir = dir
		if r := runEnv(t, o, "start", "worker", "--approval", "ask"); r.exit != 0 {
			t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
		}
		f.wantArgv("-n", "proj", "--model", "sonnet", "--effort", "high")
	})

	t.Run("run --approval plan", func(t *testing.T) {
		f := newFake(t)
		f.agent("claude")
		o := f.opts()
		o.stdin = "check plan\n"
		if r := runEnv(t, o, "run", "worker", "--approval", "plan"); r.exit != 0 {
			t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
		}
		f.wantArgv("-p", "--permission-mode", "plan", "--model", "sonnet", "--effort", "high")
	})

	t.Run("shorthand gig --approval ask worker", func(t *testing.T) {
		f := newFake(t)
		f.agent("claude")
		dir := filepath.Join(t.TempDir(), "proj")
		mkdir(t, dir)
		o := f.opts()
		o.dir = dir
		if r := runEnv(t, o, "--approval", "ask", "worker"); r.exit != 0 {
			t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
		}
		f.wantArgv("-n", "proj", "--model", "sonnet", "--effort", "high")
	})

	t.Run("--approval --json treats --json as value", func(t *testing.T) {
		r := runEnv(t, opts{}, "who", "--approval", "--json")
		if r.exit != 2 || r.stdout != "" || !strings.Contains(r.stderr, `"--json"`) {
			t.Errorf("exit %d, stdout %q, stderr %q", r.exit, r.stdout, r.stderr)
		}
		// Verify error envelope is NOT emitted when --json was consumed by --approval.
		var js map[string]any
		if r.stdout != "" && json.Unmarshal([]byte(r.stdout), &js) == nil {
			t.Errorf("unexpected JSON output: %s", r.stdout)
		}
	})
}

func TestApproval_Completion(t *testing.T) {
	o := opts{env: isolatedPATH(t)}
	checkCompletion(t, o, []string{"bypass", "ask", "plan"}, ":4", "who", "--approval", "")
	checkCompletion(t, o, []string{"bypass", "ask"}, ":4", "who", "--cli", "codex", "--approval", "")
	checkCompletion(t, o, []string{"bypass"}, ":4", "who", "--cli", "pi", "--approval", "")
	checkCompletion(t, o, []string{"plan"}, ":4", "start", "--cli", "claude", "--approval", "p")
	checkCompletion(t, o, []string{"bypass", "ask", "plan"}, ":4", "run", "--cli", "kimi", "--approval", "")
	checkCompletion(t, o, []string{"review", "research"}, ":4", "--approval", "ask", "re")
}
