package clis

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestDecode_UnknownKeysUnderMCP(t *testing.T) {
	for _, tc := range []struct {
		name, body, want string
	}{
		{"mcp", "start: [a]\nmcp: { extra: x }\n", "extra"},
		{"mcp.installer", "start: [a]\nmcp: { installer: { reader: json-map, extra: y }, path: ~/.a.json, key: mcpServers }\n", "extra"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := decode([]byte(tc.body)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want unknown key %q named", err, tc.want)
			}
		})
	}
}

func TestValidate_MCP(t *testing.T) {
	cases := []struct {
		name, body, wantErr string
	}{
		{
			"valid json-map with project",
			`start: [a]
mcp:
  installer: { reader: json-map }
  path: "${A_HOME:-~/.a}/mcp.json"
  project: ".mcp.json"
  key: "mcpServers"
`,
			"",
		},
		{
			"valid toml-table without project",
			`start: [a]
mcp:
  installer: { reader: toml-table }
  path: "~/.a/config.toml"
  key: "mcp_servers"
`,
			"",
		},
		{
			"valid opencode-json dot key",
			`start: [a]
mcp:
  installer: { reader: opencode-json }
  path: "/etc/opencode/opencode.json"
  project: "opencode.json"
  key: "mcp.servers"
`,
			"",
		},
		{
			"missing installer",
			"start: [a]\nmcp: { path: ~/.a.json, key: mcpServers }\n",
			"mcp.installer",
		},
		{
			"empty installer reader",
			"start: [a]\nmcp: { installer: {}, path: ~/.a.json, key: mcpServers }\n",
			"mcp.installer.reader",
		},
		{
			"unknown installer reader",
			"start: [a]\nmcp: { installer: { reader: xml-map }, path: ~/.a.json, key: mcpServers }\n",
			"mcp.installer.reader",
		},
		{
			"missing path",
			"start: [a]\nmcp: { installer: { reader: json-map }, key: mcpServers }\n",
			"mcp.path",
		},
		{
			"relative path",
			"start: [a]\nmcp: { installer: { reader: json-map }, path: mcp.json, key: mcpServers }\n",
			"mcp.path",
		},
		{
			"dotdot in path",
			"start: [a]\nmcp: { installer: { reader: json-map }, path: '~/.a/../mcp.json', key: mcpServers }\n",
			"mcp.path",
		},
		{
			"dotdot in env default path",
			"start: [a]\nmcp: { installer: { reader: json-map }, path: '${A_HOME:-~/..}/mcp.json', key: mcpServers }\n",
			"mcp.path",
		},
		{
			"extra dollar in path",
			"start: [a]\nmcp: { installer: { reader: json-map }, path: '~/.a/$FOO.json', key: mcpServers }\n",
			"mcp.path",
		},
		{
			"project leading slash",
			"start: [a]\nmcp: { installer: { reader: json-map }, path: ~/.a.json, project: /mcp.json, key: mcpServers }\n",
			"mcp.project",
		},
		{
			"project leading tilde",
			"start: [a]\nmcp: { installer: { reader: json-map }, path: ~/.a.json, project: ~/.mcp.json, key: mcpServers }\n",
			"mcp.project",
		},
		{
			"project dotdot",
			"start: [a]\nmcp: { installer: { reader: json-map }, path: ~/.a.json, project: ../mcp.json, key: mcpServers }\n",
			"mcp.project",
		},
		{
			"project dollar",
			"start: [a]\nmcp: { installer: { reader: json-map }, path: ~/.a.json, project: $A/mcp.json, key: mcpServers }\n",
			"mcp.project",
		},
		{
			"missing key",
			"start: [a]\nmcp: { installer: { reader: json-map }, path: ~/.a.json }\n",
			"mcp.key",
		},
		{
			"empty key",
			"start: [a]\nmcp: { installer: { reader: json-map }, path: ~/.a.json, key: '' }\n",
			"mcp.key",
		},
		{
			"leading dot in key",
			"start: [a]\nmcp: { installer: { reader: json-map }, path: ~/.a.json, key: .mcpServers }\n",
			"mcp.key",
		},
		{
			"trailing dot in key",
			"start: [a]\nmcp: { installer: { reader: json-map }, path: ~/.a.json, key: mcpServers. }\n",
			"mcp.key",
		},
		{
			"empty middle segment in key",
			"start: [a]\nmcp: { installer: { reader: json-map }, path: ~/.a.json, key: mcp..servers }\n",
			"mcp.key",
		},
		{
			"space in key segment",
			"start: [a]\nmcp: { installer: { reader: json-map }, path: ~/.a.json, key: 'mcp servers' }\n",
			"mcp.key",
		},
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

func TestFlatten_MCPInheritanceAndReplaceWhole(t *testing.T) {
	root := t.TempDir()
	writeUser(t, root, "inherits", "extends: claude\n")
	writeUser(t, root, "replaced", `extends: claude
mcp:
  installer: { reader: toml-table }
  path: "~/.my/config.toml"
  key: "mcp_servers"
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
	if !inh.HasMCP() || !reflect.DeepEqual(inh.MCP, claudeDef.MCP) {
		t.Errorf("inherits.MCP = %+v, want %+v", inh.MCP, claudeDef.MCP)
	}

	rep, err := s.Lookup("replaced")
	if err != nil {
		t.Fatal(err)
	}
	wantRep := &MCP{
		Installer: &MCPInstaller{Reader: MCPInstallerTOMLTable},
		Path:      "~/.my/config.toml",
		Key:       "mcp_servers",
	}
	if !reflect.DeepEqual(rep.MCP, wantRep) {
		t.Errorf("replaced.MCP = %+v, want %+v (project cleared on replace-whole)", rep.MCP, wantRep)
	}
	// Mutating child must not mutate parent.
	rep.MCP.Key = "mutated"
	if claudeDef.MCP.Key != "mcpServers" {
		t.Errorf("claude.MCP mutated: %+v", claudeDef.MCP)
	}
}

func TestLoad_InvalidMCPFailsOpenWithWarning(t *testing.T) {
	root := t.TempDir()
	p := writeUser(t, root, "badmcp", "start: [badmcp]\nmcp: { installer: { reader: bogus }, path: ~/.b.json, key: mcpServers }\n")
	s, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Lookup("badmcp"); err == nil {
		t.Error("badmcp loaded despite invalid mcp.installer.reader")
	}
	if len(s.Warnings) != 1 || !strings.Contains(s.Warnings[0], p) || !strings.Contains(s.Warnings[0], "mcp.installer.reader") {
		t.Errorf("warnings = %v, want warning naming %s and mcp.installer.reader", s.Warnings, p)
	}
}

func TestLoad_ShippedMCPFacts(t *testing.T) {
	s, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Warnings) != 0 {
		t.Fatalf("warnings = %v", s.Warnings)
	}

	want := map[string]MCP{
		"claude": {
			Installer: &MCPInstaller{Reader: MCPInstallerJSONMap},
			Path:      "${CLAUDE_CONFIG_DIR:-~}/.claude.json",
			Project:   ".mcp.json",
			Key:       "mcpServers",
		},
		"codex": {
			Installer: &MCPInstaller{Reader: MCPInstallerTOMLTable},
			Path:      "${CODEX_HOME:-~/.codex}/config.toml",
			Project:   ".codex/config.toml",
			Key:       "mcp_servers",
		},
		"pi": {
			Installer: &MCPInstaller{Reader: MCPInstallerJSONMap},
			Path:      "${PI_CODING_AGENT_DIR:-~/.pi/agent}/mcp.json",
			Project:   ".pi/mcp.json",
			Key:       "mcpServers",
		},
		"agy": {
			Installer: &MCPInstaller{Reader: MCPInstallerJSONMap},
			Path:      "~/.gemini/config/mcp_config.json",
			Key:       "mcpServers",
		},
		"copilot": {
			Installer: &MCPInstaller{Reader: MCPInstallerJSONMap},
			Path:      "${COPILOT_HOME:-~/.copilot}/mcp-config.json",
			Project:   ".mcp.json",
			Key:       "mcpServers",
		},
		"opencode": {
			Installer: &MCPInstaller{Reader: MCPInstallerOpenCodeJSON},
			Path:      "${XDG_CONFIG_HOME:-~/.config}/opencode/opencode.json",
			Project:   "opencode.json",
			Key:       "mcp.servers",
		},
		"kimi": {
			Installer: &MCPInstaller{Reader: MCPInstallerJSONMap},
			Path:      "${KIMI_CODE_HOME:-~/.kimi-code}/mcp.json",
			Project:   ".mcp.json",
			Key:       "mcpServers",
		},
	}

	for name, w := range want {
		t.Run(name, func(t *testing.T) {
			d, err := s.Lookup(name)
			if err != nil {
				t.Fatal(err)
			}
			if !d.HasMCP() {
				t.Fatalf("%s: HasMCP() = false", name)
			}
			if !reflect.DeepEqual(d.MCP, &w) {
				t.Errorf("mcp = %+v, want %+v", d.MCP, &w)
			}
			full := d.Full()
			if !reflect.DeepEqual(full.MCP, &w) {
				t.Errorf("Full().MCP = %+v, want %+v", full.MCP, &w)
			}
			yv := d.YAMLView()
			if !reflect.DeepEqual(yv.MCP, &w) {
				t.Errorf("YAMLView().MCP = %+v, want %+v", yv.MCP, &w)
			}
			sumJSON, err := json.Marshal(d.Summary())
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(sumJSON), `"mcp"`) {
				t.Errorf("Summary() JSON must omit mcp, got %s", sumJSON)
			}
		})
	}
}
