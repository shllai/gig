package clis

import (
	"reflect"
	"strings"
	"testing"
)

func TestDecode_UnknownKeyUnderApproval(t *testing.T) {
	if _, err := decode([]byte("start: [a]\napproval: { default: bypass, modess: { bypass: [] } }\n")); err == nil || !strings.Contains(err.Error(), "modess") {
		t.Errorf("err = %v, want unknown key modess named", err)
	}
}

func TestValidate_Approval(t *testing.T) {
	cases := []struct {
		name, body, wantErr string
	}{
		{"valid all three", "start: [a, '{approval}']\napproval: { default: bypass, modes: { bypass: ['--yolo'], ask: [], plan: ['--plan'] } }\n", ""},
		{"valid default omitted with bypass", "start: [a, '{approval}']\napproval: { modes: { bypass: [] } }\n", ""},
		{"valid explicit ask default without bypass", "start: [a, '{approval}']\napproval: { default: ask, modes: { ask: [] } }\n", ""},
		{"empty modes", "start: [a]\napproval: { default: bypass, modes: {} }\n", "approval.modes"},
		{"missing modes", "start: [a]\napproval: { default: bypass }\n", "approval.modes"},
		{"unknown mode", "start: [a]\napproval: { default: bypass, modes: { nope: ['--x'] } }\n", `approval.modes: "nope" is not a known mode`},
		{"empty arg inside mode", "start: [a]\napproval: { default: bypass, modes: { bypass: [''] } }\n", "must not be empty"},
		{"placeholder inside mode", "start: [a]\napproval: { default: bypass, modes: { bypass: ['{model}'] } }\n", "{model}"},
		{"unknown default", "start: [a]\napproval: { default: yolo, modes: { bypass: [] } }\n", "approval.default"},
		{"default not in modes", "start: [a]\napproval: { default: plan, modes: { bypass: [], ask: [] } }\n", "approval.default"},
		{"missing default without bypass", "start: [a]\napproval: { modes: { ask: [] } }\n", "approval.default is required"},
		{"embedded placeholder in start", "start: [a, '--mode={approval}']\n", "{approval} must be its own argument element"},
		{"embedded placeholder in run", "start: [a]\nrun: [a, '--mode={approval}']\n", "{approval} must be its own argument element"},
		{"standalone placeholder in start and run", "start: [a, '{approval}']\nrun: [a, -p, '{approval}']\n", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r, err := decode([]byte(c.body))
			if err == nil {
				err = r.validate()
			}
			switch {
			case c.wantErr == "" && err != nil:
				t.Errorf("unexpected error %v", err)
			case c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)):
				t.Errorf("err = %v, want it to contain %q", err, c.wantErr)
			}
		})
	}
}

func TestFlatten_ApprovalAndCanDerivation(t *testing.T) {
	t.Run("canonical can.approval derivation and default normalization", func(t *testing.T) {
		root := t.TempDir()
		writeUser(t, root, "custom", `description: custom
start: [custom, "{approval}"]
approval:
  modes:
    plan: ["--plan"]
    bypass: ["--yolo"]
    ask: []
`)
		s, err := Load(root)
		if err != nil {
			t.Fatal(err)
		}
		if len(s.Warnings) != 0 {
			t.Fatalf("warnings = %v", s.Warnings)
		}
		d, err := s.Lookup("custom")
		if err != nil {
			t.Fatal(err)
		}
		if d.DefaultApproval() != ApprovalBypass {
			t.Errorf("DefaultApproval = %q, want bypass", d.DefaultApproval())
		}
		if got, want := d.Can.Approval, []string{ApprovalBypass, ApprovalAsk, ApprovalPlan}; !reflect.DeepEqual(got, want) {
			t.Errorf("can.approval = %v, want %v", got, want)
		}
		args, err := d.ApprovalArgs(ApprovalPlan)
		if err != nil || !reflect.DeepEqual(args, []string{"--plan"}) {
			t.Errorf("ApprovalArgs(plan) = %v, %v", args, err)
		}
		if _, err := d.ApprovalArgs("nope"); err == nil {
			t.Error("expected error for unknown approval mode")
		}
		full := d.Full()
		if full.Approval == nil || !reflect.DeepEqual(full.Can.Approval, []string{ApprovalBypass, ApprovalAsk, ApprovalPlan}) {
			t.Errorf("Full() approval = %+v, can = %+v", full.Approval, full.Can)
		}
		yv := d.YAMLView()
		if yv.Approval == nil || !reflect.DeepEqual(yv.Can.Approval, []string{ApprovalBypass, ApprovalAsk, ApprovalPlan}) {
			t.Errorf("YAMLView() approval = %+v, can = %+v", yv.Approval, yv.Can)
		}
	})

	t.Run("extends inherits and replaces whole", func(t *testing.T) {
		root := t.TempDir()
		writeUser(t, root, "inherits", "extends: claude\n")
		writeUser(t, root, "replaced", `extends: claude
approval:
  default: ask
  modes:
    ask: []
`)
		s, err := Load(root)
		if err != nil {
			t.Fatal(err)
		}
		if len(s.Warnings) != 0 {
			t.Fatalf("warnings = %v", s.Warnings)
		}
		inh, err := s.Lookup("inherits")
		if err != nil {
			t.Fatal(err)
		}
		if inh.Approval == nil || !reflect.DeepEqual(inh.Can.Approval, []string{ApprovalBypass, ApprovalAsk, ApprovalPlan}) {
			t.Errorf("inherits approval = %+v, can = %+v", inh.Approval, inh.Can.Approval)
		}
		rep, err := s.Lookup("replaced")
		if err != nil {
			t.Fatal(err)
		}
		if rep.DefaultApproval() != ApprovalAsk || !reflect.DeepEqual(rep.Can.Approval, []string{ApprovalAsk}) {
			t.Errorf("replaced default=%q can=%v", rep.DefaultApproval(), rep.Can.Approval)
		}
	})

	t.Run("conflicting explicit can.approval fails", func(t *testing.T) {
		root := t.TempDir()
		p := writeUser(t, root, "badcan", `start: [a, "{approval}"]
approval:
  default: bypass
  modes:
    bypass: ["--yolo"]
    ask: []
can:
  approval: [bypass]
`)
		s, err := Load(root)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Lookup("badcan"); err == nil {
			t.Error("expected badcan to fail flattening")
		}
		if len(s.Warnings) != 1 || !strings.Contains(s.Warnings[0], p) || !strings.Contains(s.Warnings[0], "can.approval disagrees with approval") {
			t.Errorf("warnings = %v", s.Warnings)
		}
	})

	t.Run("explicit can.approval without approval fails", func(t *testing.T) {
		root := t.TempDir()
		p := writeUser(t, root, "noapp", `start: [a]
can:
  approval: [bypass]
`)
		s, err := Load(root)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Lookup("noapp"); err == nil {
			t.Error("expected noapp to fail flattening")
		}
		if len(s.Warnings) != 1 || !strings.Contains(s.Warnings[0], p) || !strings.Contains(s.Warnings[0], "can.approval disagrees with approval") {
			t.Errorf("warnings = %v", s.Warnings)
		}
	})
}

func TestLoad_ShippedApprovalAndByteIdenticalDefaults(t *testing.T) {
	s, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Warnings) != 0 {
		t.Fatalf("warnings = %v", s.Warnings)
	}

	want := map[string]struct {
		canApproval []string
		modes       map[string][]string
		start       []string
		run         []string
	}{
		"claude": {
			canApproval: []string{"bypass", "ask", "plan"},
			modes: map[string][]string{
				"bypass": {"--permission-mode", "bypassPermissions"},
				"ask":    {},
				"plan":   {"--permission-mode", "plan"},
			},
			start: []string{"claude", "--permission-mode", "bypassPermissions", "-n", "proj", "--model", "m", "--effort", "e"},
			run:   []string{"claude", "-p", "--permission-mode", "bypassPermissions", "--model", "m", "--effort", "e"},
		},
		"codex": {
			canApproval: []string{"bypass", "ask"},
			modes: map[string][]string{
				"bypass": {"--dangerously-bypass-approvals-and-sandbox"},
				"ask":    {},
			},
			start: []string{"codex", "--dangerously-bypass-approvals-and-sandbox", "-m", "m", "-c", "model_reasoning_effort=e"},
			run:   []string{"codex", "exec", "--dangerously-bypass-approvals-and-sandbox", "-m", "m", "-c", "model_reasoning_effort=e"},
		},
		"pi": {
			canApproval: []string{"bypass"},
			modes: map[string][]string{
				"bypass": {},
			},
			start: []string{"pi", "--model", "m", "--thinking", "e"},
			run:   []string{"pi", "-p", "--model", "m", "--thinking", "e"},
		},
		"agy": {
			canApproval: []string{"bypass", "ask", "plan"},
			modes: map[string][]string{
				"bypass": {"--dangerously-skip-permissions"},
				"ask":    {},
				"plan":   {"--mode", "plan"},
			},
			start: []string{"agy", "--dangerously-skip-permissions", "--model", "m", "--effort", "e"},
			run:   []string{"agy", "--dangerously-skip-permissions", "--print-timeout", "120m", "--model", "m", "--effort", "e"},
		},
		"copilot": {
			canApproval: []string{"bypass", "ask", "plan"},
			modes: map[string][]string{
				"bypass": {"--yolo"},
				"ask":    {},
				"plan":   {"--plan"},
			},
			start: []string{"copilot", "--yolo", "--model", "m", "--reasoning-effort", "e"},
			run:   []string{"copilot", "--yolo", "-s", "--model", "m", "--reasoning-effort", "e"},
		},
		"opencode": {
			canApproval: []string{"bypass", "ask"},
			modes: map[string][]string{
				"bypass": {"--auto"},
				"ask":    {},
			},
			start: []string{"opencode", "--auto", "-m", "m"},
			run:   []string{"opencode", "run", "--auto", "-m", "m"},
		},
		"kimi": {
			canApproval: []string{"bypass", "ask", "plan"},
			modes: map[string][]string{
				"bypass": {"--auto"},
				"ask":    {},
				"plan":   {"--plan"},
			},
			start: []string{"kimi", "--auto", "-m", "m"},
			run:   []string{"kimi", "-m", "m"},
		},
	}

	for name, w := range want {
		t.Run(name, func(t *testing.T) {
			d, err := s.Lookup(name)
			if err != nil {
				t.Fatal(err)
			}
			if d.Approval == nil {
				t.Fatalf("%s: Approval is nil", name)
			}
			if d.DefaultApproval() != ApprovalBypass {
				t.Errorf("%s: DefaultApproval = %q, want bypass", name, d.DefaultApproval())
			}
			if !reflect.DeepEqual(d.Can.Approval, w.canApproval) {
				t.Errorf("%s: Can.Approval = %v, want %v", name, d.Can.Approval, w.canApproval)
			}
			if !reflect.DeepEqual(d.Approval.Modes, w.modes) {
				t.Errorf("%s: Modes = %v, want %v", name, d.Approval.Modes, w.modes)
			}
			vars := Vars{
				Model:    "m",
				Effort:   "e",
				Dir:      "proj",
				Role:     "worker",
				Approval: d.Approval.Modes[d.DefaultApproval()],
			}
			if got := Substitute(d.Start, vars); !reflect.DeepEqual(got, w.start) {
				t.Errorf("%s: default start = %v, want %v", name, got, w.start)
			}
			if got := Substitute(d.Run, vars); !reflect.DeepEqual(got, w.run) {
				t.Errorf("%s: default run = %v, want %v", name, got, w.run)
			}
			chk, err := d.StartForInstallCheck("")
			if err != nil || len(chk) == 0 || chk[0] != name {
				t.Errorf("%s: StartForInstallCheck = %v, %v", name, chk, err)
			}
		})
	}
}
