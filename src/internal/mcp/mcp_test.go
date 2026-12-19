package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"github.com/sahil87/gig/internal/clis"
)

func testDef(name, reader, path, key string) *clis.Definition {
	return &clis.Definition{
		Name: name,
		MCP: &clis.MCP{
			Installer: &clis.MCPInstaller{Reader: reader},
			Path:      path,
			Key:       key,
		},
	}
}

func TestValidation_ToolServerArgvURLAndEnvNoSecretEcho(t *testing.T) {
	if !ValidTool("hexokit") || ValidTool("bad tool") || ValidTool("-bad") || ValidTool("") {
		t.Error("ValidTool failed cases")
	}
	for _, ok := range []string{"linear", "my_srv-1", "a.b"} {
		if !ValidServerName(ok) {
			t.Errorf("ValidServerName(%q) = false, want true", ok)
		}
	}
	for _, bad := range []string{"", ".dot", "-dash", "a/b", "a b", "a\nb"} {
		if ValidServerName(bad) {
			t.Errorf("ValidServerName(%q) = true, want false", bad)
		}
	}

	if err := ValidateArgv(nil); err == nil {
		t.Error("expected error for empty argv")
	}
	if err := ValidateArgv([]string{""}); err == nil {
		t.Error("expected error for empty argv[0]")
	}
	if err := ValidateArgv([]string{"npx", "bad\narg"}); err == nil {
		t.Error("expected error for control char in argv")
	}
	if err := ValidateArgv([]string{"npx", "-y", "linear-mcp"}); err != nil {
		t.Errorf("unexpected argv error: %v", err)
	}

	if u, err := ValidateURL("https://mcp.example.com/sse"); err != nil || u != "https://mcp.example.com/sse" {
		t.Errorf("ValidateURL valid = %q, %v", u, err)
	}
	const secretCreds = "user:supersecretpass99"
	if _, err := ValidateURL("https://" + secretCreds + "@mcp.example.com/sse"); err == nil {
		t.Fatal("expected error for URL with embedded credentials")
	} else if strings.Contains(err.Error(), "supersecretpass99") || strings.Contains(err.Error(), "user") {
		t.Errorf("ValidateURL leaked secret in error: %v", err)
	}
	for _, badURL := range []string{"", "ftp://example.com", "https://", "https://bad host/path", "https://a.com/\n"} {
		if _, err := ValidateURL(badURL); err == nil {
			t.Errorf("ValidateURL(%q) succeeded, want error", badURL)
		}
	}

	envMap, err := ParseEnvFlags([]string{"API_KEY=$MY_API_KEY", "DEBUG=1", "FLAG=true", "OFF=0", "NO=false"})
	if err != nil {
		t.Fatalf("ParseEnvFlags valid: %v", err)
	}
	wantEnv := map[string]string{"API_KEY": "$MY_API_KEY", "DEBUG": "1", "FLAG": "true", "OFF": "0", "NO": "false"}
	if !reflect.DeepEqual(envMap, wantEnv) {
		t.Errorf("env = %+v, want %+v", envMap, wantEnv)
	}

	const secretVal = "sk-live-do-not-echo-98765"
	if _, err := ParseEnvFlags([]string{"LINEAR_API_KEY=" + secretVal}); err == nil {
		t.Fatal("expected error for literal secret env value")
	} else {
		if !strings.Contains(err.Error(), "LINEAR_API_KEY") {
			t.Errorf("error should name key LINEAR_API_KEY, got %v", err)
		}
		if strings.Contains(err.Error(), secretVal) {
			t.Errorf("ParseEnvFlags leaked secret value in error: %v", err)
		}
	}
	if _, err := ParseEnvFlags([]string{"1BAD=$FOO"}); err == nil {
		t.Error("expected error for invalid env key name")
	}
	if _, err := ParseEnvFlags([]string{"noequals"}); err == nil {
		t.Error("expected error for missing '='")
	}
}

func TestSafeFileIO_RefusesDotDotSymlinkFIFOAndOversize(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	// .. in expanded path
	defDotDot := testDef("bad", clis.MCPInstallerJSONMap, "${BAD_DIR:-~/.x}/mcp.json", "mcpServers")
	t.Setenv("BAD_DIR", home+"/../escape")
	rows, err := ListRows([]*clis.Definition{defDotDot}, func(*clis.Definition) bool { return true })
	if err != nil {
		t.Fatalf("ListRows fail-open returned err: %v", err)
	}
	if len(rows) != 1 || rows[0].Detail == "" {
		t.Errorf("expected fail-open detail for .. path, got %+v", rows)
	}

	// Symlink refusal
	realCfg := filepath.Join(t.TempDir(), "real.json")
	if err := os.WriteFile(realCfg, []byte(`{"mcpServers":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	symCfg := filepath.Join(home, "sym.json")
	if err := os.Symlink(realCfg, symCfg); err != nil {
		t.Fatal(err)
	}
	defSym := testDef("sym", clis.MCPInstallerJSONMap, symCfg, "mcpServers")
	rows, err = ListRows([]*clis.Definition{defSym}, func(*clis.Definition) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || !strings.Contains(rows[0].Detail, "symlink") {
		t.Errorf("expected symlink refusal in detail, got %+v", rows)
	}
	out := Install(InstallOptions{
		Root: t.TempDir(),
		By:   "hexokit",
		Name: "linear",
		Spec: ServerSpec{Transport: TransportStdio, Argv: []string{"npx", "linear"}},
		CLIs: []*clis.Definition{defSym},
	})
	if !out.Failed || out.CLIs[0].Action != ActionFailed {
		t.Errorf("install through symlink should fail, got %+v", out)
	}

	// FIFO refusal without blocking
	fifoCfg := filepath.Join(home, "fifo.json")
	if err := syscall.Mkfifo(fifoCfg, 0o600); err != nil {
		t.Fatal(err)
	}
	defFIFO := testDef("fifo", clis.MCPInstallerJSONMap, fifoCfg, "mcpServers")
	rows, err = ListRows([]*clis.Definition{defFIFO}, func(*clis.Definition) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Detail == "" {
		t.Errorf("expected FIFO refusal in detail, got %+v", rows)
	}

	// Oversized file refusal (> 4 MiB)
	bigCfg := filepath.Join(home, "big.json")
	bigData := make([]byte, MaxConfigSize+10)
	for i := range bigData {
		bigData[i] = ' '
	}
	if err := os.WriteFile(bigCfg, bigData, 0o600); err != nil {
		t.Fatal(err)
	}
	defBig := testDef("big", clis.MCPInstallerJSONMap, bigCfg, "mcpServers")
	rows, err = ListRows([]*clis.Definition{defBig}, func(*clis.Definition) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Detail == "" {
		t.Errorf("expected oversize refusal in detail, got %+v", rows)
	}
}

func TestListRows_RedactsSecretsAndReadsServerUrl(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	claudePath := filepath.Join(home, ".claude.json")
	claudeBody := `{
  "mcpServers": {
    "user-stdio": {
      "command": "node",
      "args": ["srv.js"],
      "env": {
        "Z_TOKEN": "top-secret-z",
        "A_KEY": "top-secret-a"
      }
    },
    "user-http": {
      "serverUrl": "https://alice:secretpass@mcp.example.com/v1",
      "headers": {
        "X-Api-Key": "header-secret-1",
        "Authorization": "Bearer header-secret-2"
      }
    },
    "linear": {
      "command": "npx",
      "args": ["-y", "linear-mcp"],
      "env": {"LINEAR_API_KEY": "$LINEAR_API_KEY"},
      "_gig_owner": "hexokit"
    }
  }
}
`
	if err := os.WriteFile(claudePath, []byte(claudeBody), 0o600); err != nil {
		t.Fatal(err)
	}

	def := testDef("agy", clis.MCPInstallerJSONMap, claudePath, "mcpServers")
	rows, err := ListRows([]*clis.Definition{def}, func(*clis.Definition) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || !rows[0].Found || len(rows[0].Servers) != 3 {
		t.Fatalf("unexpected rows: %+v", rows)
	}

	b, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	encoded := string(b)
	for _, secret := range []string{"top-secret-z", "top-secret-a", "secretpass", "alice", "header-secret-1", "header-secret-2"} {
		if strings.Contains(encoded, secret) {
			t.Errorf("ListRows leaked secret %q in JSON:\n%s", secret, encoded)
		}
	}

	s0 := rows[0].Servers[0]
	if s0.Name != "user-stdio" || s0.Owner != OwnerUser || s0.Transport != TransportStdio ||
		!reflect.DeepEqual(s0.Command, []string{"node", "srv.js"}) ||
		!reflect.DeepEqual(s0.EnvKeys, []string{"A_KEY", "Z_TOKEN"}) {
		t.Errorf("s0 = %+v", s0)
	}
	s1 := rows[0].Servers[1]
	if s1.Name != "user-http" || s1.Owner != OwnerUser || s1.Transport != TransportHTTP ||
		s1.URL != "https://mcp.example.com/v1" ||
		!reflect.DeepEqual(s1.HeaderKeys, []string{"Authorization", "X-Api-Key"}) {
		t.Errorf("s1 = %+v", s1)
	}
	s2 := rows[0].Servers[2]
	if s2.Name != "linear" || s2.Owner != "hexokit" || s2.Transport != TransportStdio ||
		!reflect.DeepEqual(s2.EnvKeys, []string{"LINEAR_API_KEY"}) {
		t.Errorf("s2 = %+v", s2)
	}
}

func TestInstallAndRemove_JSONMapAndOpenCodeJSON(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".config", "gig")
	t.Setenv("HOME", home)

	claudePath := filepath.Join(home, ".claude.json")
	origClaude := "{\n  \"theme\": \"dark\",\n  \"mcpServers\": {\n    \"user-srv\": {\n      \"command\": \"echo\",\n      \"args\": [\n        \"hi\"\n      ]\n    },\n    \"other-tool-srv\": {\n      \"url\": \"https://other.example.com\",\n      \"_gig_owner\": \"othertool\"\n    }\n  }\n}\n"
	if err := os.WriteFile(claudePath, []byte(origClaude), 0o600); err != nil {
		t.Fatal(err)
	}
	opencodePath := filepath.Join(home, ".config", "opencode", "opencode.json")

	claudeDef := testDef("claude", clis.MCPInstallerJSONMap, claudePath, "mcpServers")
	opencodeDef := testDef("opencode", clis.MCPInstallerOpenCodeJSON, opencodePath, "mcp.servers")

	// Dry-run writes nothing
	dry := Install(InstallOptions{
		Root:   root,
		By:     "hexokit",
		Name:   "linear",
		Spec:   ServerSpec{Transport: TransportStdio, Argv: []string{"npx", "-y", "linear-mcp"}, Env: map[string]string{"LINEAR_API_KEY": "$LINEAR_API_KEY"}},
		CLIs:   []*clis.Definition{claudeDef, opencodeDef},
		DryRun: true,
	})
	if dry.Failed || dry.CLIs[0].Action != ActionWouldWrite || dry.CLIs[1].Action != ActionWouldWrite {
		t.Fatalf("dry run = %+v", dry)
	}
	if data, _ := os.ReadFile(claudePath); string(data) != origClaude {
		t.Error("dry-run modified claude.json")
	}
	if _, err := os.Stat(opencodePath); !os.IsNotExist(err) {
		t.Error("dry-run created opencode.json")
	}
	if _, err := os.Stat(RecordPath(root, "hexokit")); !os.IsNotExist(err) {
		t.Error("dry-run created mcp.d record")
	}

	// Real install
	res := Install(InstallOptions{
		Root: root,
		By:   "hexokit",
		Name: "linear",
		Spec: ServerSpec{Transport: TransportStdio, Argv: []string{"npx", "-y", "linear-mcp"}, Env: map[string]string{"LINEAR_API_KEY": "$LINEAR_API_KEY"}},
		CLIs: []*clis.Definition{claudeDef, opencodeDef},
	})
	if res.Failed || res.CLIs[0].Action != ActionWritten || res.CLIs[1].Action != ActionWritten {
		t.Fatalf("install = %+v", res)
	}

	// Verify opencode shape
	ocData, err := os.ReadFile(opencodePath)
	if err != nil {
		t.Fatal(err)
	}
	var ocDoc map[string]any
	if err := json.Unmarshal(ocData, &ocDoc); err != nil {
		t.Fatal(err)
	}
	mcpObj := ocDoc["mcp"].(map[string]any)
	serversObj := mcpObj["servers"].(map[string]any)
	linObj := serversObj["linear"].(map[string]any)
	if linObj["type"] != "local" || linObj["_gig_owner"] != "hexokit" {
		t.Errorf("opencode linear = %+v", linObj)
	}
	if _, ok := linObj["environment"].(map[string]any)["LINEAR_API_KEY"]; !ok {
		t.Errorf("opencode missing environment: %+v", linObj)
	}

	// Repeat install is unchanged
	again := Install(InstallOptions{
		Root: root,
		By:   "hexokit",
		Name: "linear",
		Spec: ServerSpec{Transport: TransportStdio, Argv: []string{"npx", "-y", "linear-mcp"}, Env: map[string]string{"LINEAR_API_KEY": "$LINEAR_API_KEY"}},
		CLIs: []*clis.Definition{claudeDef, opencodeDef},
	})
	if again.Failed || again.CLIs[0].Action != ActionUnchanged || again.CLIs[1].Action != ActionUnchanged {
		t.Errorf("repeat install = %+v, want unchanged", again)
	}

	// Collisions: user-owned and other-tool-owned are refused without modifying file
	beforeCollision, _ := os.ReadFile(claudePath)
	collUser := Install(InstallOptions{
		Root: root,
		By:   "hexokit",
		Name: "user-srv",
		Spec: ServerSpec{Transport: TransportHTTP, URL: "https://example.com"},
		CLIs: []*clis.Definition{claudeDef},
	})
	if !collUser.Failed || collUser.CLIs[0].Action != ActionFailed || !strings.Contains(collUser.CLIs[0].Error, "user-owned") {
		t.Errorf("user collision = %+v", collUser)
	}
	if after, _ := os.ReadFile(claudePath); string(after) != string(beforeCollision) {
		t.Error("user collision modified file")
	}

	collOther := Install(InstallOptions{
		Root: root,
		By:   "hexokit",
		Name: "other-tool-srv",
		Spec: ServerSpec{Transport: TransportHTTP, URL: "https://example.com"},
		CLIs: []*clis.Definition{claudeDef},
	})
	if !collOther.Failed || collOther.CLIs[0].Action != ActionFailed || !strings.Contains(collOther.CLIs[0].Error, "othertool") {
		t.Errorf("other-tool collision = %+v", collOther)
	}
	if after, _ := os.ReadFile(claudePath); string(after) != string(beforeCollision) {
		t.Error("other-tool collision modified file")
	}

	// Remove with user-owned name leaves user-srv untouched and reports absent
	rmUser := Remove(RemoveOptions{Root: root, By: "hexokit", Name: "user-srv", CLIs: []*clis.Definition{claudeDef}, Explicit: true})
	if rmUser.Failed || rmUser.CLIs[0].Action != ActionAbsent {
		t.Errorf("rm user-owned = %+v", rmUser)
	}

	// Remove linear restores claude.json identically
	rmLin := Remove(RemoveOptions{Root: root, By: "hexokit", Name: "linear", CLIs: []*clis.Definition{claudeDef, opencodeDef}})
	if rmLin.Failed || rmLin.CLIs[0].Action != ActionRemoved || rmLin.CLIs[1].Action != ActionRemoved || !rmLin.RecordRemoved {
		t.Errorf("rm linear = %+v", rmLin)
	}
	if after, _ := os.ReadFile(claudePath); string(after) != origClaude {
		t.Errorf("claude.json after rm:\n%s\nwant:\n%s", after, origClaude)
	}
	if _, err := os.Stat(RecordPath(root, "hexokit")); !os.IsNotExist(err) {
		t.Error("expected mcp.d record to be deleted when empty")
	}
}

func TestInstallAndRemove_TOMLTablePreservesCommentsAndSubtables(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".config", "gig")
	t.Setenv("HOME", home)

	codexPath := filepath.Join(home, ".codex", "config.toml")
	if err := os.MkdirAll(filepath.Dir(codexPath), 0o755); err != nil {
		t.Fatal(err)
	}
	orig := `# User header comment
model = "gpt-6.3-astra"

[features]
codex_hooks = true

# User MCP server
[mcp_servers.user_one]
command = "python3"
args = ["-m", "user_mcp"]

[mcp_servers.other_one]
url = "https://other.example.com"
_gig_owner = "othertool"
`
	if err := os.WriteFile(codexPath, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	codexDef := testDef("codex", clis.MCPInstallerTOMLTable, codexPath, "mcp_servers")

	// Install stdio with env and a dotted server name (requires TOML quoting)
	res1 := Install(InstallOptions{
		Root: root,
		By:   "hexokit",
		Name: "my.linear",
		Spec: ServerSpec{Transport: TransportStdio, Argv: []string{"npx", "-y", "linear-mcp"}, Env: map[string]string{"LINEAR_API_KEY": "$LINEAR_API_KEY"}},
		CLIs: []*clis.Definition{codexDef},
	})
	if res1.Failed || res1.CLIs[0].Action != ActionWritten {
		t.Fatalf("toml install 1 = %+v", res1)
	}

	// Install http server
	res2 := Install(InstallOptions{
		Root: root,
		By:   "hexokit",
		Name: "remote",
		Spec: ServerSpec{Transport: TransportHTTP, URL: "https://mcp.example.com"},
		CLIs: []*clis.Definition{codexDef},
	})
	if res2.Failed || res2.CLIs[0].Action != ActionWritten {
		t.Fatalf("toml install 2 = %+v", res2)
	}

	bodyBytes, _ := os.ReadFile(codexPath)
	body := string(bodyBytes)
	for _, want := range []string{
		`# User header comment`,
		`[features]`,
		`[mcp_servers.user_one]`,
		`[mcp_servers.other_one]`,
		`[mcp_servers."my.linear"]`,
		`[mcp_servers."my.linear".env]`,
		`LINEAR_API_KEY = "$LINEAR_API_KEY"`,
		`[mcp_servers.remote]`,
		`url = "https://mcp.example.com"`,
		`_gig_owner = "hexokit"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("toml missing %q:\n%s", want, body)
		}
	}

	// Idempotent re-install
	again := Install(InstallOptions{
		Root: root,
		By:   "hexokit",
		Name: "my.linear",
		Spec: ServerSpec{Transport: TransportStdio, Argv: []string{"npx", "-y", "linear-mcp"}, Env: map[string]string{"LINEAR_API_KEY": "$LINEAR_API_KEY"}},
		CLIs: []*clis.Definition{codexDef},
	})
	if again.Failed || again.CLIs[0].Action != ActionUnchanged {
		t.Errorf("toml repeat install = %+v, want unchanged", again)
	}

	// Collision with user_one refuses
	coll := Install(InstallOptions{
		Root: root,
		By:   "hexokit",
		Name: "user_one",
		Spec: ServerSpec{Transport: TransportHTTP, URL: "https://x.com"},
		CLIs: []*clis.Definition{codexDef},
	})
	if !coll.Failed || coll.CLIs[0].Action != ActionFailed {
		t.Errorf("toml user collision = %+v", coll)
	}

	// Remove all for hexokit (Name == "") removes both my.linear (with .env subtable) and remote, restoring orig
	rmAll := Remove(RemoveOptions{Root: root, By: "hexokit", CLIs: []*clis.Definition{codexDef}})
	if rmAll.Failed || rmAll.CLIs[0].Action != ActionRemoved || rmAll.CLIs[0].Removed != 2 || !rmAll.RecordRemoved {
		t.Errorf("toml rm all = %+v", rmAll)
	}
	afterBytes, _ := os.ReadFile(codexPath)
	if string(afterBytes) != orig {
		t.Errorf("toml after rm all:\n%q\nwant:\n%q", string(afterBytes), orig)
	}
}

func TestStatus_CurrentStaleDanglingMissingAndHTTP(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".config", "gig")
	t.Setenv("HOME", home)
	binDir := t.TempDir()
	t.Setenv("PATH", binDir)

	fakeBin := filepath.Join(binDir, "my-mcp")
	if err := os.WriteFile(fakeBin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	claudePath := filepath.Join(home, ".claude.json")
	codexPath := filepath.Join(home, ".codex", "config.toml")
	claudeDef := testDef("claude", clis.MCPInstallerJSONMap, claudePath, "mcpServers")
	codexDef := testDef("codex", clis.MCPInstallerTOMLTable, codexPath, "mcp_servers")

	// Install stdio and http into claude only (codex missing)
	Install(InstallOptions{
		Root: root,
		By:   "hexokit",
		Name: "local_srv",
		Spec: ServerSpec{Transport: TransportStdio, Argv: []string{"my-mcp", "--flag"}},
		CLIs: []*clis.Definition{claudeDef},
	})
	Install(InstallOptions{
		Root: root,
		By:   "hexokit",
		Name: "remote_srv",
		Spec: ServerSpec{Transport: TransportHTTP, URL: "https://mcp.example.com"},
		CLIs: []*clis.Definition{claudeDef},
	})

	// Add an orphaned mark directly on disk
	data, _ := os.ReadFile(claudePath)
	edited := strings.Replace(string(data), `"remote_srv": {`, `"orphan": {"command":"echo","_gig_owner":"hexokit"},`+"\n    "+`"remote_srv": {`, 1)
	if err := os.WriteFile(claudePath, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}

	records, warns := ReadRecords(root)
	if len(warns) != 0 {
		t.Fatalf("unexpected record warnings: %v", warns)
	}

	rows, err := Status(StatusOptions{
		Root:      root,
		All:       []*clis.Definition{claudeDef, codexDef},
		Installed: func(d *clis.Definition) bool { return d.Name == "claude" || d.Name == "codex" },
		Records:   records,
	})
	if err != nil {
		t.Fatal(err)
	}

	got := map[string]StatusRow{}
	for _, r := range rows {
		got[r.CLI+":"+r.Tool+":"+r.Server] = r
	}

	if r := got["claude:hexokit:local_srv"]; r.State != StateCurrent || !r.Current || r.Runnable == nil || !*r.Runnable {
		t.Errorf("local_srv = %+v, want current/runnable=true", r)
	}
	if r := got["claude:hexokit:remote_srv"]; r.State != StateCurrent || !r.Current || r.Runnable != nil {
		t.Errorf("remote_srv = %+v, want current/runnable=nil", r)
	}
	if r := got["claude:hexokit:orphan"]; r.State != StateStale || r.Current {
		t.Errorf("orphan = %+v, want stale", r)
	}
	if r := got["codex:hexokit:local_srv"]; r.State != StateMissing || r.Present {
		t.Errorf("codex missing = %+v, want missing", r)
	}

	// Remove my-mcp from PATH -> local_srv becomes dangling
	if err := os.Remove(fakeBin); err != nil {
		t.Fatal(err)
	}
	rows, err = Status(StatusOptions{
		Root:      root,
		All:       []*clis.Definition{claudeDef},
		Installed: func(*clis.Definition) bool { return true },
		Records:   records,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.Server == "local_srv" {
			if r.State != StateDangling || r.Runnable == nil || *r.Runnable {
				t.Errorf("local_srv without binary = %+v, want dangling", r)
			}
		}
	}
}

func TestStatus_TOMLHeaderSubtableAndEmptyArgsDrift(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".config", "gig")
	t.Setenv("HOME", home)
	binDir := t.TempDir()
	t.Setenv("PATH", binDir)
	if err := os.WriteFile(filepath.Join(binDir, "bare-mcp"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	codexPath := filepath.Join(home, ".codex", "config.toml")
	codexDef := testDef("codex", clis.MCPInstallerTOMLTable, codexPath, "mcp_servers")

	// Install bare stdio server (no args) and http server
	if r := Install(InstallOptions{
		Root: root,
		By:   "hexokit",
		Name: "bare_srv",
		Spec: ServerSpec{Transport: TransportStdio, Argv: []string{"bare-mcp"}},
		CLIs: []*clis.Definition{codexDef},
	}); r.Failed {
		t.Fatalf("install bare_srv: %+v", r)
	}
	if r := Install(InstallOptions{
		Root: root,
		By:   "hexokit",
		Name: "hdr_srv",
		Spec: ServerSpec{Transport: TransportHTTP, URL: "https://mcp.example.com"},
		CLIs: []*clis.Definition{codexDef},
	}); r.Failed {
		t.Fatalf("install hdr_srv: %+v", r)
	}

	// Hand-edit config.toml: add empty `args = []` to bare_srv and `[mcp_servers.hdr_srv.http_headers]` subtable
	bodyBytes, err := os.ReadFile(codexPath)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(bodyBytes),
		"command = \"bare-mcp\"\n",
		"command = \"bare-mcp\"\nargs = []\n", 1)
	edited += "\n[mcp_servers.hdr_srv.http_headers]\nAuthorization = \"Bearer secret-tok\"\n"
	if err := os.WriteFile(codexPath, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}

	records, _ := ReadRecords(root)
	rows, err := Status(StatusOptions{
		Root:      root,
		All:       []*clis.Definition{codexDef},
		Installed: func(*clis.Definition) bool { return true },
		Records:   records,
	})
	if err != nil {
		t.Fatal(err)
	}
	bySrv := map[string]StatusRow{}
	for _, r := range rows {
		bySrv[r.Server] = r
	}
	if r := bySrv["bare_srv"]; r.State != StateStale || r.Current {
		t.Errorf("bare_srv with hand-added args = [] got %+v, want stale", r)
	}
	if r := bySrv["hdr_srv"]; r.State != StateStale || r.Current {
		t.Errorf("hdr_srv with hand-added http_headers subtable got %+v, want stale", r)
	}

	// ListRows still surfaces header keys without leaking secret values
	listRows, err := ListRows([]*clis.Definition{codexDef}, func(*clis.Definition) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	rawJSON, _ := json.Marshal(listRows)
	if strings.Contains(string(rawJSON), "secret-tok") {
		t.Errorf("ListRows leaked TOML header secret: %s", rawJSON)
	}
	var hdrKeys []string
	for _, s := range listRows[0].Servers {
		if s.Name == "hdr_srv" {
			hdrKeys = s.HeaderKeys
		}
	}
	if !reflect.DeepEqual(hdrKeys, []string{"Authorization"}) {
		t.Errorf("hdr_srv HeaderKeys = %v, want [Authorization]", hdrKeys)
	}
}

func TestListRows_TOMLInlineTableWithTrailingComment(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	codexPath := filepath.Join(home, ".codex", "config.toml")
	if err := os.MkdirAll(filepath.Dir(codexPath), 0o755); err != nil {
		t.Fatal(err)
	}
	tomlBody := `[mcp_servers.commented]
command = "node"
env = { A_KEY = "secret-a", B_KEY = "val#with#hash" } # trailing env comment
http_headers = { Authorization = "Bearer secret-b" } # trailing header comment
`
	if err := os.WriteFile(codexPath, []byte(tomlBody), 0o600); err != nil {
		t.Fatal(err)
	}
	codexDef := testDef("codex", clis.MCPInstallerTOMLTable, codexPath, "mcp_servers")

	rows, err := ListRows([]*clis.Definition{codexDef}, func(*clis.Definition) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || len(rows[0].Servers) != 1 {
		t.Fatalf("unexpected rows: %+v", rows)
	}
	srv := rows[0].Servers[0]
	if !reflect.DeepEqual(srv.EnvKeys, []string{"A_KEY", "B_KEY"}) {
		t.Errorf("EnvKeys = %v, want [A_KEY B_KEY]", srv.EnvKeys)
	}
	if !reflect.DeepEqual(srv.HeaderKeys, []string{"Authorization"}) {
		t.Errorf("HeaderKeys = %v, want [Authorization]", srv.HeaderKeys)
	}
	rawJSON, _ := json.Marshal(rows)
	for _, secret := range []string{"secret-a", "val#with#hash", "secret-b"} {
		if strings.Contains(string(rawJSON), secret) {
			t.Errorf("ListRows leaked inline secret %q: %s", secret, rawJSON)
		}
	}
}
