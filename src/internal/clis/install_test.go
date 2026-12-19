package clis

import (
	"reflect"
	"strings"
	"testing"
)

func TestDecode_UnknownKeysUnderInstall(t *testing.T) {
	for _, tc := range []struct {
		name, body, want string
	}{
		{"install", "start: [a]\ninstall: { extra: x }\n", "extra"},
		{"install.methods", "start: [a]\ninstall: { methods: [{ manager: brew, pkg: x }] }\n", "pkg"},
		{"install.acp_adapter", "start: [a]\ninstall: { acp_adapter: { binary: x, pkg: y } }\n", "pkg"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := decode([]byte(tc.body)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want unknown key %q named", err, tc.want)
			}
		})
	}
}

func TestValidate_Install(t *testing.T) {
	cases := []struct {
		name, body, wantErr string
	}{
		{
			"full valid with acp_adapter",
			`start: [a]
install:
  methods:
    - manager: brew
      check: [brew, --version]
      install: [brew, install, a]
      upgrade: [brew, upgrade, a]
    - manager: npm
      install: [npm, install, -g, a]
  acp_adapter:
    binary: a-acp
    methods:
      - manager: npm
        install: [npm, install, -g, a-acp]
        upgrade: [npm, install, -g, a-acp@latest]
`,
			"",
		},
		{
			"all 8 closed managers valid",
			`start: [a]
install:
  methods:
    - { manager: brew, install: [brew, install, a] }
    - { manager: npm, install: [npm, i, -g, a] }
    - { manager: uv, install: [uv, tool, install, a] }
    - { manager: bun, install: [bun, add, -g, a] }
    - { manager: pip, install: [pip, install, a] }
    - { manager: cargo, install: [cargo, install, a] }
    - { manager: script, install: [sh, -c, "true"] }
    - { manager: binary, upgrade: [my-updater] }
`,
			"",
		},
		{
			"acp_adapter only without cli methods",
			`start: [a]
install:
  acp_adapter:
    binary: a-acp
    methods:
      - { manager: npm, install: [npm, i, -g, a-acp] }
`,
			"",
		},
		{"empty install", "start: [a]\ninstall: {}\n", "install must define methods or acp_adapter"},
		{"unknown manager", "start: [a]\ninstall: { methods: [{ manager: apt, install: [apt, install, a] }] }\n", "not a known manager"},
		{"duplicate manager", "start: [a]\ninstall: { methods: [{ manager: brew, install: [brew, install, a] }, { manager: brew, upgrade: [brew, upgrade, a] }] }\n", `duplicate manager "brew"`},
		{"missing install and upgrade", "start: [a]\ninstall: { methods: [{ manager: brew, check: [brew, --version] }] }\n", "at least one of install or upgrade is required"},
		{"empty check argv", "start: [a]\ninstall: { methods: [{ manager: brew, check: [], install: [brew, install, a] }] }\n", "install.methods[0].check"},
		{"empty install argv", "start: [a]\ninstall: { methods: [{ manager: brew, install: [] }] }\n", "install.methods[0].install"},
		{"empty upgrade argv", "start: [a]\ninstall: { methods: [{ manager: brew, upgrade: [] }] }\n", "install.methods[0].upgrade"},
		{"empty element in check", "start: [a]\ninstall: { methods: [{ manager: brew, check: [brew, ''], install: [brew, install, a] }] }\n", "install.methods[0].check[1] must not be empty"},
		{"empty element in install", "start: [a]\ninstall: { methods: [{ manager: brew, install: [brew, ''] }] }\n", "install.methods[0].install[1] must not be empty"},
		{"empty element in upgrade", "start: [a]\ninstall: { methods: [{ manager: brew, upgrade: [brew, ''] }] }\n", "install.methods[0].upgrade[1] must not be empty"},
		{"placeholder in check", "start: [a]\ninstall: { methods: [{ manager: brew, check: [brew, '{dir}'], install: [brew, install, a] }] }\n", "install.methods[0].check"},
		{"placeholder in install", "start: [a]\ninstall: { methods: [{ manager: brew, install: [brew, install, '{model}'] }] }\n", "install.methods[0].install"},
		{"placeholder in upgrade", "start: [a]\ninstall: { methods: [{ manager: brew, upgrade: [brew, upgrade, '{effort}'] }] }\n", "install.methods[0].upgrade"},
		{"acp empty binary", "start: [a]\ninstall: { acp_adapter: { binary: '', methods: [{ manager: npm, install: [npm, i, a] }] } }\n", "install.acp_adapter.binary"},
		{"acp binary with slash", "start: [a]\ninstall: { acp_adapter: { binary: a/b, methods: [{ manager: npm, install: [npm, i, a] }] } }\n", "install.acp_adapter.binary"},
		{"acp binary with space", "start: [a]\ninstall: { acp_adapter: { binary: 'a b', methods: [{ manager: npm, install: [npm, i, a] }] } }\n", "install.acp_adapter.binary"},
		{"acp empty methods", "start: [a]\ninstall: { acp_adapter: { binary: a-acp, methods: [] } }\n", "install.acp_adapter.methods"},
		{"acp duplicate manager", "start: [a]\ninstall: { acp_adapter: { binary: a-acp, methods: [{ manager: npm, install: [npm, i, a] }, { manager: npm, upgrade: [npm, i, a] }] } }\n", `install.acp_adapter.methods[1]: duplicate manager "npm"`},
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

func TestFlatten_InstallInheritanceAndReplaceWhole(t *testing.T) {
	root := t.TempDir()
	writeUser(t, root, "inherits", "extends: claude\n")
	writeUser(t, root, "replaced", `extends: claude
install:
  methods:
    - manager: uv
      install: [uv, tool, install, my-claude]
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
	claudeDef, err := s.Lookup("claude")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(inh.Install, claudeDef.Install) {
		t.Errorf("inherits.Install = %+v, want %+v", inh.Install, claudeDef.Install)
	}

	rep, err := s.Lookup("replaced")
	if err != nil {
		t.Fatal(err)
	}
	wantRep := &Install{
		Methods: []InstallMethod{
			{Manager: InstallManagerUV, Install: []string{"uv", "tool", "install", "my-claude"}},
		},
	}
	if !reflect.DeepEqual(rep.Install, wantRep) {
		t.Errorf("replaced.Install = %+v, want %+v (acp_adapter cleared)", rep.Install, wantRep)
	}
	// Mutating child's Install slice must not affect parent or raw.
	rep.Install.Methods[0].Install[0] = "mutated"
	rep2, _ := s.Lookup("replaced")
	if rep2.Install.Methods[0].Install[0] != "uv" && rep2 != rep {
		t.Errorf("mutating Install leaked: %v", rep2.Install)
	}
	// Verify claudeDef was untouched.
	if claudeDef.Install.ACPAdapter == nil || claudeDef.Install.ACPAdapter.Binary != "claude-agent-acp" {
		t.Errorf("claude.Install mutated: %+v", claudeDef.Install)
	}
}

func TestLoad_InvalidInstallFailsOpenWithWarning(t *testing.T) {
	root := t.TempDir()
	p := writeUser(t, root, "badinstall", "start: [badinstall]\ninstall: { methods: [{ manager: apt, install: [apt, install, x] }] }\n")
	s, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Lookup("badinstall"); err == nil {
		t.Error("badinstall loaded despite invalid install.methods[].manager")
	}
	if len(s.Warnings) != 1 || !strings.Contains(s.Warnings[0], p) || !strings.Contains(s.Warnings[0], "not a known manager") {
		t.Errorf("warnings = %v, want warning naming %s and invalid manager", s.Warnings, p)
	}
}

func TestLoad_ShippedInstallFacts(t *testing.T) {
	s, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Warnings) != 0 {
		t.Fatalf("warnings = %v", s.Warnings)
	}

	want := map[string]Install{
		"claude": {
			Methods: []InstallMethod{
				{Manager: InstallManagerBrew, Install: []string{"brew", "install", "--cask", "claude-code"}, Upgrade: []string{"brew", "upgrade", "--cask", "claude-code"}},
				{Manager: InstallManagerNPM, Install: []string{"npm", "install", "-g", "@anthropic-ai/claude-code"}, Upgrade: []string{"npm", "install", "-g", "@anthropic-ai/claude-code@latest"}},
			},
			ACPAdapter: &ACPAdapterInstall{
				Binary: "claude-agent-acp",
				Methods: []InstallMethod{
					{Manager: InstallManagerNPM, Install: []string{"npm", "install", "-g", "@agentclientprotocol/claude-agent-acp"}, Upgrade: []string{"npm", "install", "-g", "@agentclientprotocol/claude-agent-acp@latest"}},
				},
			},
		},
		"codex": {
			Methods: []InstallMethod{
				{Manager: InstallManagerBrew, Install: []string{"brew", "install", "--cask", "codex"}, Upgrade: []string{"brew", "upgrade", "--cask", "codex"}},
				{Manager: InstallManagerNPM, Install: []string{"npm", "install", "-g", "@openai/codex"}, Upgrade: []string{"npm", "install", "-g", "@openai/codex@latest"}},
			},
			ACPAdapter: &ACPAdapterInstall{
				Binary: "codex-acp",
				Methods: []InstallMethod{
					{Manager: InstallManagerBrew, Install: []string{"brew", "install", "codex-acp"}, Upgrade: []string{"brew", "upgrade", "codex-acp"}},
					{Manager: InstallManagerNPM, Install: []string{"npm", "install", "-g", "@agentclientprotocol/codex-acp"}, Upgrade: []string{"npm", "install", "-g", "@agentclientprotocol/codex-acp@latest"}},
				},
			},
		},
		"pi": {
			Methods: []InstallMethod{
				{Manager: InstallManagerBrew, Install: []string{"brew", "install", "pi-coding-agent"}, Upgrade: []string{"brew", "upgrade", "pi-coding-agent"}},
				{Manager: InstallManagerNPM, Install: []string{"npm", "install", "-g", "@earendil-works/pi-coding-agent"}, Upgrade: []string{"npm", "install", "-g", "@earendil-works/pi-coding-agent@latest"}},
			},
			ACPAdapter: &ACPAdapterInstall{
				Binary: "pi-acp",
				Methods: []InstallMethod{
					{Manager: InstallManagerNPM, Install: []string{"npm", "install", "-g", "pi-acp"}, Upgrade: []string{"npm", "install", "-g", "pi-acp@latest"}},
				},
			},
		},
		"agy": {
			Methods: []InstallMethod{
				{Manager: InstallManagerBrew, Install: []string{"brew", "install", "--cask", "antigravity-cli"}, Upgrade: []string{"brew", "upgrade", "--cask", "antigravity-cli"}},
			},
		},
		"copilot": {
			Methods: []InstallMethod{
				{Manager: InstallManagerBrew, Install: []string{"brew", "install", "--cask", "copilot-cli"}, Upgrade: []string{"brew", "upgrade", "--cask", "copilot-cli"}},
				{Manager: InstallManagerNPM, Install: []string{"npm", "install", "-g", "@github/copilot"}, Upgrade: []string{"npm", "install", "-g", "@github/copilot@latest"}},
			},
		},
		"opencode": {
			Methods: []InstallMethod{
				{Manager: InstallManagerBrew, Install: []string{"brew", "install", "opencode"}, Upgrade: []string{"brew", "upgrade", "opencode"}},
				{Manager: InstallManagerNPM, Install: []string{"npm", "install", "-g", "opencode-ai"}, Upgrade: []string{"npm", "install", "-g", "opencode-ai@latest"}},
			},
		},
		"kimi": {
			Methods: []InstallMethod{
				{Manager: InstallManagerBrew, Install: []string{"brew", "install", "kimi-code"}, Upgrade: []string{"brew", "upgrade", "kimi-code"}},
				{Manager: InstallManagerNPM, Install: []string{"npm", "install", "-g", "@moonshot-ai/kimi-code"}, Upgrade: []string{"npm", "install", "-g", "@moonshot-ai/kimi-code@latest"}},
			},
		},
	}

	for name, w := range want {
		t.Run(name, func(t *testing.T) {
			d, err := s.Lookup(name)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(d.Install, &w) {
				t.Errorf("install = %+v, want %+v", d.Install, &w)
			}
			full := d.Full()
			if !reflect.DeepEqual(full.Install, &w) {
				t.Errorf("Full().Install = %+v, want %+v", full.Install, &w)
			}
			yv := d.YAMLView()
			if !reflect.DeepEqual(yv.Install, &w) {
				t.Errorf("YAMLView().Install = %+v, want %+v", yv.Install, &w)
			}
		})
	}
}
