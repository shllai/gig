package clis

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestDecode_UnknownKeysUnderStaticFacts(t *testing.T) {
	for _, tc := range []struct {
		name, body, want string
	}{
		{"meta", "start: [a]\nmeta: { title: x }\n", "title"},
		{"home", "start: [a]\nhome: { dir: ~/.x }\n", "dir"},
		{"instructions", "start: [a]\ninstructions: { global: [~/.x] }\n", "global"},
		{"commands", "start: [a]\ncommands: { user: [~/.x] }\n", "user"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := decode([]byte(tc.body)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want unknown key %q named", err, tc.want)
			}
		})
	}
}

func TestValidate_Meta(t *testing.T) {
	cases := []struct {
		name, body, wantErr string
	}{
		{"full valid", "start: [a]\nmeta: { display_name: 'My CLI', homepage: 'https://example.com/docs', icon: 'my-cli-1' }\n", ""},
		{"http homepage", "start: [a]\nmeta: { homepage: 'http://localhost:8080' }\n", ""},
		{"empty meta", "start: [a]\nmeta: {}\n", ""},
		{"icon uppercase", "start: [a]\nmeta: { icon: 'MyCLI' }\n", "meta.icon"},
		{"icon space", "start: [a]\nmeta: { icon: 'bad icon' }\n", "meta.icon"},
		{"icon leading dash", "start: [a]\nmeta: { icon: '-bad' }\n", "meta.icon"},
		{"icon too long", "start: [a]\nmeta: { icon: '" + strings.Repeat("a", 33) + "' }\n", "meta.icon"},
		{"icon max len 32", "start: [a]\nmeta: { icon: '" + strings.Repeat("a", 32) + "' }\n", ""},
		{"homepage ftp", "start: [a]\nmeta: { homepage: 'ftp://example.com' }\n", "meta.homepage"},
		{"homepage whitespace", "start: [a]\nmeta: { homepage: 'https://example.com/a b' }\n", "meta.homepage"},
		{"homepage no host", "start: [a]\nmeta: { homepage: 'https://' }\n", "meta.homepage"},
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

func TestValidate_Home(t *testing.T) {
	cases := []struct {
		name, body, wantErr string
	}{
		{"env and tilde", "start: [a]\nhome: { env: MY_CLI_HOME, default: '~/.mycli' }\n", ""},
		{"bare tilde", "start: [a]\nhome: { default: '~' }\n", ""},
		{"absolute", "start: [a]\nhome: { default: '/opt/mycli' }\n", ""},
		{"missing default", "start: [a]\nhome: { env: MY_CLI_HOME }\n", "home.default"},
		{"empty default", "start: [a]\nhome: { default: '' }\n", "home.default"},
		{"relative default", "start: [a]\nhome: { default: 'relative/dir' }\n", "home.default"},
		{"dollar in default", "start: [a]\nhome: { default: '~/$USER/.mycli' }\n", "home.default"},
		{"dotdot in default", "start: [a]\nhome: { default: '~/a/../b' }\n", "home.default"},
		{"env with dollar", "start: [a]\nhome: { env: '$MY_CLI_HOME', default: '~/.mycli' }\n", "home.env"},
		{"env starting digit", "start: [a]\nhome: { env: '1BAD', default: '~/.mycli' }\n", "home.env"},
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

func TestValidate_InstructionsAndCommands(t *testing.T) {
	cases := []struct {
		name, body, wantErr string
	}{
		{"instructions valid", "start: [a]\ninstructions: { user: ['${X:-~/.x}/CLAUDE.md', '/etc/AGENTS.md'], project: ['AGENTS.md', '.claude/CLAUDE.md'] }\n", ""},
		{"commands valid", "start: [a]\ncommands: { dirs: ['~/.x/commands', '${Y:-/opt}/cmds'], project: ['.x/commands'] }\n", ""},
		{"instructions user relative", "start: [a]\ninstructions: { user: ['CLAUDE.md'] }\n", "instructions.user"},
		{"instructions user bare env", "start: [a]\ninstructions: { user: ['$HOME/CLAUDE.md'] }\n", "instructions.user"},
		{"instructions user dotdot", "start: [a]\ninstructions: { user: ['~/.x/../CLAUDE.md'] }\n", "instructions.user"},
		{"instructions user env default trailing dotdot", "start: [a]\ninstructions: { user: ['${X:-~/..}/CLAUDE.md'] }\n", "instructions.user"},
		{"instructions user env default abs trailing dotdot", "start: [a]\ninstructions: { user: ['${X:-/a/..}'] }\n", "instructions.user"},
		{"instructions project dotdot", "start: [a]\ninstructions: { project: ['../CLAUDE.md'] }\n", "instructions.project"},
		{"instructions project abs", "start: [a]\ninstructions: { project: ['/etc/CLAUDE.md'] }\n", "instructions.project"},
		{"instructions project tilde", "start: [a]\ninstructions: { project: ['~/CLAUDE.md'] }\n", "instructions.project"},
		{"instructions project dollar", "start: [a]\ninstructions: { project: ['$X/CLAUDE.md'] }\n", "instructions.project"},
		{"commands dirs dotdot", "start: [a]\ncommands: { dirs: ['${X:-~/.x}/../cmds'] }\n", "commands.dirs"},
		{"commands dirs env default trailing dotdot", "start: [a]\ncommands: { dirs: ['${X:-~/..}/cmds'] }\n", "commands.dirs"},
		{"commands dirs env default abs trailing dotdot", "start: [a]\ncommands: { dirs: ['${X:-/a/..}'] }\n", "commands.dirs"},
		{"commands dirs relative", "start: [a]\ncommands: { dirs: ['cmds'] }\n", "commands.dirs"},
		{"commands project dotdot", "start: [a]\ncommands: { project: ['a/../b'] }\n", "commands.project"},
		{"commands project abs", "start: [a]\ncommands: { project: ['/tmp/cmds'] }\n", "commands.project"},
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

func TestExpandHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	override := t.TempDir()

	t.Run("env absolute wins", func(t *testing.T) {
		t.Setenv("GIG_TEST_CLI_HOME", override)
		got, err := ExpandHome(&Home{Env: "GIG_TEST_CLI_HOME", Default: "~/.mycli"})
		if err != nil || got != override {
			t.Errorf("got = %q, err = %v; want %q", got, err, override)
		}
	})

	t.Run("env unset falls back to tilde default", func(t *testing.T) {
		t.Setenv("GIG_TEST_CLI_HOME", "")
		got, err := ExpandHome(&Home{Env: "GIG_TEST_CLI_HOME", Default: "~/.mycli"})
		want := filepath.Join(home, ".mycli")
		if err != nil || got != want {
			t.Errorf("got = %q, err = %v; want %q", got, err, want)
		}
	})

	t.Run("env relative falls back to default", func(t *testing.T) {
		t.Setenv("GIG_TEST_CLI_HOME", "relative/path")
		got, err := ExpandHome(&Home{Env: "GIG_TEST_CLI_HOME", Default: "~/.mycli"})
		want := filepath.Join(home, ".mycli")
		if err != nil || got != want {
			t.Errorf("got = %q, err = %v; want %q", got, err, want)
		}
	})

	t.Run("absolute default without HOME", func(t *testing.T) {
		t.Setenv("HOME", "")
		got, err := ExpandHome(&Home{Default: "/opt/mycli"})
		if err != nil || got != "/opt/mycli" {
			t.Errorf("got = %q, err = %v; want /opt/mycli", got, err)
		}
	})

	t.Run("relative HOME errors on tilde default", func(t *testing.T) {
		t.Setenv("HOME", "rel")
		if _, err := ExpandHome(&Home{Default: "~/.mycli"}); err == nil {
			t.Error("expected error when $HOME is relative")
		}
	})

	t.Run("nil home errors", func(t *testing.T) {
		if _, err := ExpandHome(nil); err == nil {
			t.Error("expected error for nil Home")
		}
	})
}

func TestFlatten_StaticFactsInheritanceAndReplacement(t *testing.T) {
	root := t.TempDir()
	writeUser(t, root, "inherits", "extends: claude\n")
	writeUser(t, root, "replaced", `extends: claude
meta: { display_name: "My Claude", icon: "my-claude" }
home: { default: "~/.myclaude" }
instructions: { user: ["~/.myclaude/INST.md"] }
commands: { project: [".myclaude/cmds"] }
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
	if inh.Meta == nil || inh.Meta.DisplayName != "Claude Code" || inh.Home == nil || inh.Home.Env != "CLAUDE_CONFIG_DIR" ||
		inh.Instructions == nil || len(inh.Instructions.User) == 0 || inh.Commands == nil || len(inh.Commands.Dirs) == 0 {
		t.Errorf("inherits did not inherit static facts from claude: meta=%+v home=%+v inst=%+v cmd=%+v",
			inh.Meta, inh.Home, inh.Instructions, inh.Commands)
	}

	rep, err := s.Lookup("replaced")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(rep.Meta, &Meta{DisplayName: "My Claude", Icon: "my-claude"}) {
		t.Errorf("replaced.Meta = %+v, want whole replacement (homepage cleared)", rep.Meta)
	}
	if !reflect.DeepEqual(rep.Home, &Home{Default: "~/.myclaude"}) {
		t.Errorf("replaced.Home = %+v, want whole replacement (env cleared)", rep.Home)
	}
	if !reflect.DeepEqual(rep.Instructions, &Instructions{User: []string{"~/.myclaude/INST.md"}}) {
		t.Errorf("replaced.Instructions = %+v, want whole replacement (project cleared)", rep.Instructions)
	}
	if !reflect.DeepEqual(rep.Commands, &Commands{Project: []string{".myclaude/cmds"}}) {
		t.Errorf("replaced.Commands = %+v, want whole replacement (dirs cleared)", rep.Commands)
	}
}

func TestLoad_InvalidStaticFactsFailOpenWithWarning(t *testing.T) {
	root := t.TempDir()
	p := writeUser(t, root, "bad", "start: [bad]\nmeta: { icon: 'BAD ICON!' }\n")
	s, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Lookup("bad"); err == nil {
		t.Error("bad definition loaded despite invalid meta.icon")
	}
	if len(s.Warnings) != 1 || !strings.Contains(s.Warnings[0], p) || !strings.Contains(s.Warnings[0], "meta.icon") {
		t.Errorf("warnings = %v, want warning naming %s and meta.icon", s.Warnings, p)
	}
}

func TestLoad_ShippedStaticFactsAndVerifiedVersions(t *testing.T) {
	s, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Warnings) != 0 {
		t.Fatalf("warnings = %v", s.Warnings)
	}
	want := map[string]struct {
		verified     string
		meta         Meta
		home         Home
		instructions Instructions
		commands     *Commands
	}{
		"claude": {
			verified:     "2.1.352",
			meta:         Meta{DisplayName: "Claude Code", Homepage: "https://docs.anthropic.com/en/docs/claude-code", Icon: "claude"},
			home:         Home{Env: "CLAUDE_CONFIG_DIR", Default: "~/.claude"},
			instructions: Instructions{User: []string{"${CLAUDE_CONFIG_DIR:-~/.claude}/CLAUDE.md"}, Project: []string{"CLAUDE.md", "CLAUDE.local.md"}},
			commands:     &Commands{Dirs: []string{"${CLAUDE_CONFIG_DIR:-~/.claude}/commands"}, Project: []string{".claude/commands"}},
		},
		"codex": {
			verified:     "0.179.0",
			meta:         Meta{DisplayName: "OpenAI Codex CLI", Homepage: "https://github.com/openai/codex", Icon: "codex"},
			home:         Home{Env: "CODEX_HOME", Default: "~/.codex"},
			instructions: Instructions{User: []string{"${CODEX_HOME:-~/.codex}/AGENTS.md", "${CODEX_HOME:-~/.codex}/AGENTS.override.md"}, Project: []string{"AGENTS.md", "AGENTS.override.md"}},
			commands:     &Commands{Dirs: []string{"${CODEX_HOME:-~/.codex}/prompts"}},
		},
		"pi": {
			verified:     "1.10.0",
			meta:         Meta{DisplayName: "pi", Homepage: "https://github.com/earendil-works/pi", Icon: "pi"},
			home:         Home{Env: "PI_CODING_AGENT_DIR", Default: "~/.pi/agent"},
			instructions: Instructions{User: []string{"${PI_CODING_AGENT_DIR:-~/.pi/agent}/AGENTS.md", "${PI_CODING_AGENT_DIR:-~/.pi/agent}/CLAUDE.md"}, Project: []string{"AGENTS.override.md", "AGENTS.md", "CLAUDE.md"}},
			commands:     &Commands{Dirs: []string{"${PI_CODING_AGENT_DIR:-~/.pi/agent}/prompts"}, Project: []string{".pi/prompts"}},
		},
		"agy": {
			verified:     "1.6.1",
			meta:         Meta{DisplayName: "Antigravity CLI", Homepage: "https://antigravity.google", Icon: "agy"},
			home:         Home{Default: "~/.gemini/config"},
			instructions: Instructions{User: []string{"~/.gemini/GEMINI.md"}, Project: []string{"GEMINI.md", "AGENTS.md", "CLAUDE.md"}},
			commands:     &Commands{Dirs: []string{"~/.gemini/config/workflows", "~/.gemini/config/global_workflows"}, Project: []string{".agents/workflows"}},
		},
		"copilot": {
			verified:     "1.0.129",
			meta:         Meta{DisplayName: "GitHub Copilot CLI", Homepage: "https://docs.github.com/en/copilot/how-tos/use-copilot-agents/use-copilot-cli", Icon: "copilot"},
			home:         Home{Env: "COPILOT_HOME", Default: "~/.copilot"},
			instructions: Instructions{User: []string{"${COPILOT_HOME:-~/.copilot}/copilot-instructions.md"}, Project: []string{".github/copilot-instructions.md", "AGENTS.md", "CLAUDE.md", ".claude/CLAUDE.md", "GEMINI.md"}},
			commands:     nil,
		},
		"opencode": {
			verified:     "2.5.1",
			meta:         Meta{DisplayName: "OpenCode", Homepage: "https://opencode.ai", Icon: "opencode"},
			home:         Home{Env: "OPENCODE_CONFIG_DIR", Default: "~/.config/opencode"},
			instructions: Instructions{User: []string{"${XDG_CONFIG_HOME:-~/.config}/opencode/AGENTS.md"}, Project: []string{"AGENTS.md", "CLAUDE.md"}},
			commands:     &Commands{Dirs: []string{"${XDG_CONFIG_HOME:-~/.config}/opencode/commands"}, Project: []string{".opencode/commands"}},
		},
		"kimi": {
			verified:     "2.10.1",
			meta:         Meta{DisplayName: "Kimi Code CLI", Homepage: "https://moonshotai.github.io/kimi-code/", Icon: "kimi"},
			home:         Home{Env: "KIMI_CODE_HOME", Default: "~/.kimi-code"},
			instructions: Instructions{User: []string{"${KIMI_CODE_HOME:-~/.kimi-code}/AGENTS.md"}, Project: []string{"AGENTS.md", "CLAUDE.md"}},
			commands:     &Commands{Project: []string{".claude/commands"}},
		},
	}

	for name, w := range want {
		t.Run(name, func(t *testing.T) {
			d, err := s.Lookup(name)
			if err != nil {
				t.Fatal(err)
			}
			if d.Verified != w.verified {
				t.Errorf("verified = %q, want %q", d.Verified, w.verified)
			}
			if !reflect.DeepEqual(d.Meta, &w.meta) {
				t.Errorf("meta = %+v, want %+v", d.Meta, &w.meta)
			}
			if !reflect.DeepEqual(d.Home, &w.home) {
				t.Errorf("home = %+v, want %+v", d.Home, &w.home)
			}
			if !reflect.DeepEqual(d.Instructions, &w.instructions) {
				t.Errorf("instructions = %+v, want %+v", d.Instructions, &w.instructions)
			}
			if !reflect.DeepEqual(d.Commands, w.commands) {
				t.Errorf("commands = %+v, want %+v", d.Commands, w.commands)
			}
			if _, err := os.Stat(filepath.Join("shipped", name+".yaml")); err != nil {
				t.Errorf("shipped yaml missing: %v", err)
			}
		})
	}
}
