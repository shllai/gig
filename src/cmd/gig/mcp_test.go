package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func mcpRig(t *testing.T, agents ...string) (*fakeEnv, opts) {
	t.Helper()
	f := newFake(t)
	for _, a := range agents {
		f.agent(a)
	}
	o := f.opts(
		"CLAUDE_CONFIG_DIR=",
		"CODEX_HOME=",
		"PI_CODING_AGENT_DIR=",
		"COPILOT_HOME=",
		"KIMI_CODE_HOME=",
		"XDG_CONFIG_HOME=",
	)
	o.env = append(o.env, "PATH="+f.bin, "XDG_STATE_HOME="+t.TempDir())
	return f, o
}

func mcpJSON(t *testing.T, r result) map[string]any {
	t.Helper()
	var env struct {
		Schema   int             `json:"schema"`
		Result   json.RawMessage `json:"result"`
		Warnings []string        `json:"warnings"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &env); err != nil {
		t.Fatalf("not JSON: %v\nstdout: %s\nstderr: %s", err, r.stdout, r.stderr)
	}
	if env.Schema != 1 {
		t.Errorf("schema = %d, want 1", env.Schema)
	}
	var out map[string]any
	if err := json.Unmarshal(env.Result, &out); err != nil {
		t.Fatalf("result not object: %v\n%s", err, env.Result)
	}
	return out
}

func mcpRows(t *testing.T, r result) []map[string]any {
	t.Helper()
	var env struct {
		Schema int             `json:"schema"`
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &env); err != nil {
		t.Fatalf("not JSON: %v\nstdout: %s\nstderr: %s", err, r.stdout, r.stderr)
	}
	if env.Schema != 1 {
		t.Errorf("schema = %d, want 1", env.Schema)
	}
	var rows []map[string]any
	if err := json.Unmarshal(env.Result, &rows); err != nil {
		t.Fatalf("result not array: %v\n%s", err, env.Result)
	}
	return rows
}

func TestMCP_InstallValidationAndNoSecretEcho(t *testing.T) {
	_, o := mcpRig(t, "claude")

	const secretVal = "sk-live-secret-token-xyzzy"
	const urlSecret = "alice:secreturlpass99"

	cases := []struct {
		name string
		args []string
	}{
		{"missing by", []string{"mcp", "install", "linear", "--", "npx", "linear"}},
		{"bad by", []string{"mcp", "install", "--by", "bad tool", "linear", "--", "npx", "linear"}},
		{"missing name", []string{"mcp", "install", "--by", "hexokit", "--", "npx", "linear"}},
		{"bad name", []string{"mcp", "install", "--by", "hexokit", "bad/name", "--", "npx", "linear"}},
		{"neither dash nor url", []string{"mcp", "install", "--by", "hexokit", "linear"}},
		{"both dash and url", []string{"mcp", "install", "--by", "hexokit", "linear", "--url", "https://mcp.example.com", "--", "npx", "linear"}},
		{"env with url", []string{"mcp", "install", "--by", "hexokit", "linear", "--url", "https://mcp.example.com", "--env", "K=$V"}},
		{"literal secret env", []string{"mcp", "install", "--by", "hexokit", "linear", "--env", "LINEAR_API_KEY=" + secretVal, "--", "npx", "linear"}},
		{"url with userinfo", []string{"mcp", "install", "--by", "hexokit", "linear", "--url", "https://" + urlSecret + "@mcp.example.com"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := runEnv(t, o, tc.args...)
			if r.exit != 2 {
				t.Errorf("exit = %d, want 2 (stdout=%q stderr=%q)", r.exit, r.stdout, r.stderr)
			}
			if strings.Contains(r.stdout, secretVal) || strings.Contains(r.stderr, secretVal) {
				t.Errorf("leaked env secret in output: stdout=%q stderr=%q", r.stdout, r.stderr)
			}
			if strings.Contains(r.stdout, "secreturlpass99") || strings.Contains(r.stderr, "secreturlpass99") {
				t.Errorf("leaked URL secret in output: stdout=%q stderr=%q", r.stdout, r.stderr)
			}
			jsonArgs := append([]string(nil), tc.args...)
			if idx := slices.Index(jsonArgs, "--"); idx >= 0 {
				jsonArgs = append(append(jsonArgs[:idx:idx], "--json"), jsonArgs[idx:]...)
			} else {
				jsonArgs = append(jsonArgs, "--json")
			}
			rj := runEnv(t, o, jsonArgs...)
			if code, _ := errorEnvelope(t, rj); rj.exit != 2 || code != "usage" {
				t.Errorf("--json exit=%d code=%q, want 2/usage", rj.exit, code)
			}
			if strings.Contains(rj.stdout, secretVal) || strings.Contains(rj.stderr, secretVal) ||
				strings.Contains(rj.stdout, "secreturlpass99") || strings.Contains(rj.stderr, "secreturlpass99") {
				t.Errorf("leaked secret in --json output: stdout=%q stderr=%q", rj.stdout, rj.stderr)
			}
		})
	}
}

func TestMCP_InstallListStatusAndRemoveLifecycle(t *testing.T) {
	f, o := mcpRig(t, "claude", "codex", "opencode")
	f.agent("linear-mcp")

	// Pre-populate user server in claude
	claudeCfg := filepath.Join(f.home, ".claude.json")
	writeFile(t, claudeCfg, `{
  "mcpServers": {
    "user-srv": {
      "command": "node",
      "args": ["user.js"],
      "env": {
        "SECRET_TOKEN": "do-not-print-me"
      }
    }
  }
}
`)

	// Dry-run does not touch disk
	dry := runEnv(t, o, "mcp", "install", "--by", "hexokit", "linear", "--env", "LINEAR_API_KEY=$LINEAR_API_KEY", "--dry-run", "--json", "--", "linear-mcp", "--stdio")
	if dry.exit != 0 {
		t.Fatalf("dry-run exit %d: %s", dry.exit, dry.stderr)
	}
	if _, err := os.Stat(filepath.Join(f.home, ".config", "gig", "mcp.d", "hexokit.yaml")); !os.IsNotExist(err) {
		t.Error("dry-run wrote mcp.d record")
	}

	// Live install across all installed CLIs (claude, codex, opencode)
	inst := runEnv(t, o, "mcp", "install", "--by", "hexokit", "linear", "--env", "LINEAR_API_KEY=$LINEAR_API_KEY", "--json", "--", "linear-mcp", "--stdio")
	if inst.exit != 0 {
		t.Fatalf("install exit %d: %s\n%s", inst.exit, inst.stderr, inst.stdout)
	}
	res := mcpJSON(t, inst)
	if res["by"] != "hexokit" || res["name"] != "linear" {
		t.Errorf("install result = %+v", res)
	}

	// Install HTTP server into claude only
	instHTTP := runEnv(t, o, "mcp", "install", "--by", "hexokit", "remote", "--cli", "claude", "--url", "https://mcp.example.com/sse")
	if instHTTP.exit != 0 {
		t.Fatalf("install http exit %d: %s", instHTTP.exit, instHTTP.stderr)
	}

	// gig mcp ls --json redacts user-srv secret and lists both user and hexokit servers
	ls := runEnv(t, o, "mcp", "ls", "--json")
	if ls.exit != 0 {
		t.Fatalf("ls exit %d: %s", ls.exit, ls.stderr)
	}
	if strings.Contains(ls.stdout, "do-not-print-me") || strings.Contains(ls.stderr, "do-not-print-me") {
		t.Errorf("mcp ls leaked env secret:\n%s", ls.stdout)
	}
	rows := mcpRows(t, ls)
	if len(rows) != 3 {
		t.Fatalf("expected 3 installed MCP CLIs, got %d: %+v", len(rows), rows)
	}

	// gig mcp ls <unknown> exits 1 with near-miss suggestion
	lsBad := runEnv(t, o, "mcp", "ls", "claud")
	if lsBad.exit != 1 || !strings.Contains(lsBad.stderr, "claude") {
		t.Errorf("ls near miss = %+v", lsBad)
	}

	// gig mcp status --json -> all current, exit 0
	st := runEnv(t, o, "mcp", "status", "--json")
	if st.exit != 0 {
		t.Fatalf("status exit %d: %s\n%s", st.exit, st.stderr, st.stdout)
	}
	stRows := mcpRows(t, st)
	for _, r := range stRows {
		if r["server"] == "linear" && r["state"] != "current" {
			t.Errorf("expected linear current, got %+v", r)
		}
		if r["server"] == "remote" {
			if r["cli"] == "claude" && r["state"] != "current" {
				t.Errorf("expected claude remote current, got %+v", r)
			}
			if r["cli"] != "claude" && r["state"] != "missing" {
				t.Errorf("expected non-claude remote missing, got %+v", r)
			}
		}
	}

	// Collision refusal on user-srv leaves claude.json untouched and exits 1
	beforeColl := readFile(t, claudeCfg)
	coll := runEnv(t, o, "mcp", "install", "--by", "hexokit", "user-srv", "--cli", "claude", "--url", "https://evil.example.com")
	if coll.exit != 1 || !strings.Contains(coll.stderr, "user-owned") {
		t.Errorf("collision = %+v", coll)
	}
	if afterColl := readFile(t, claudeCfg); afterColl != beforeColl {
		t.Error("collision modified claude.json")
	}

	// Partial failure with unknown --cli still writes valid target and exits 1
	part := runEnv(t, o, "mcp", "install", "--by", "othertool", "sentry", "--cli", "bogus", "--cli", "claude", "--url", "https://sentry.example.com")
	if part.exit != 1 {
		t.Errorf("partial failure exit = %d, want 1", part.exit)
	}
	if !strings.Contains(readFile(t, claudeCfg), "sentry") {
		t.Error("valid sibling --cli claude was skipped on bogus sibling")
	}

	// Dangling detection when linear-mcp disappears from PATH -> exit 1
	if err := os.Remove(filepath.Join(f.bin, "linear-mcp")); err != nil {
		t.Fatal(err)
	}
	stDang := runEnv(t, o, "mcp", "status", "--json")
	if stDang.exit != 1 {
		t.Errorf("dangling status exit = %d, want 1", stDang.exit)
	}

	// Remove hexokit entries across all CLIs (works even if codex binary removed from PATH)
	if err := os.Remove(filepath.Join(f.bin, "codex")); err != nil {
		t.Fatal(err)
	}
	rm := runEnv(t, o, "mcp", "rm", "--by", "hexokit", "--json")
	if rm.exit != 0 {
		t.Fatalf("rm exit %d: %s", rm.exit, rm.stderr)
	}
	rmRes := mcpJSON(t, rm)
	if rmRes["record_removed"] != true {
		t.Errorf("expected record_removed=true, got %+v", rmRes)
	}
	// User server and othertool server survive intact
	afterRm := readFile(t, claudeCfg)
	if !strings.Contains(afterRm, "user-srv") || !strings.Contains(afterRm, "sentry") || strings.Contains(afterRm, "linear") {
		t.Errorf("unexpected claude.json after rm:\n%s", afterRm)
	}
}

func TestCLIsShowAndFullIncludeMCP(t *testing.T) {
	_, o := mcpRig(t, "claude")

	rShow := runEnv(t, o, "clis", "show", "claude", "--json")
	if rShow.exit != 0 {
		t.Fatalf("clis show exit %d: %s", rShow.exit, rShow.stderr)
	}
	resShow := mcpJSON(t, rShow)
	mcpObj, ok := resShow["mcp"].(map[string]any)
	if !ok || mcpObj["key"] != "mcpServers" {
		t.Errorf("clis show missing mcp: %+v", resShow)
	}

	rFull := runEnv(t, o, "clis", "--json", "--full")
	if rFull.exit != 0 {
		t.Fatalf("clis --full exit %d: %s", rFull.exit, rFull.stderr)
	}
	for _, row := range mcpRows(t, rFull) {
		if row["mcp"] == nil {
			t.Errorf("clis --full row %v missing mcp", row["name"])
		}
	}

	rCompact := runEnv(t, o, "clis", "--json")
	if rCompact.exit != 0 {
		t.Fatalf("clis --json exit %d: %s", rCompact.exit, rCompact.stderr)
	}
	for _, row := range mcpRows(t, rCompact) {
		if _, has := row["mcp"]; has {
			t.Errorf("compact clis --json row %v must omit mcp", row["name"])
		}
	}
}

func TestMCP_CompletionAndHelpDump(t *testing.T) {
	o := opts{env: isolatedPATH(t)}
	checkCompletionRequest(t, o, "__completeNoDesc", []string{"install", "ls", "rm", "status"}, ":4", "mcp", "")
	allCLIs := []string{"agy", "claude", "codex", "copilot", "kimi", "opencode", "pi"}
	checkCompletion(t, o, allCLIs, ":4", "mcp", "ls", "")
	checkCompletion(t, o, allCLIs, ":4", "mcp", "install", "--cli", "")
	checkCompletion(t, o, allCLIs, ":4", "mcp", "rm", "--cli", "")

	r := run(t, "help-dump")
	if r.exit != 0 {
		t.Fatalf("help-dump exit %d", r.exit)
	}
	var doc struct {
		Root struct {
			Commands []struct {
				Name     string `json:"name"`
				Commands []struct {
					Name string `json:"name"`
				} `json:"commands"`
			} `json:"commands"`
		} `json:"root"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &doc); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range doc.Root.Commands {
		if cmd.Name == "mcp" {
			have := map[string]bool{}
			for _, sub := range cmd.Commands {
				have[sub.Name] = true
			}
			for _, want := range []string{"ls", "status", "install", "rm"} {
				if !have[want] {
					t.Errorf("help-dump mcp lacks %q", want)
				}
			}
			return
		}
	}
	t.Error("help-dump tree lacks mcp")
}

func TestTelemetry_MCPRecordsNothing(t *testing.T) {
	binary := releaseBinary(t)
	f := newFake(t)
	f.uploader()
	f.agent("claude")
	noticeShownLongAgo(t, f.home)
	proxy, attempts := tripwire(t)
	o := f.opts(append(proxy,
		"CLAUDE_CONFIG_DIR=",
		"PATH="+f.bin+string(os.PathListSeparator)+"/usr/bin:/bin",
		"XDG_STATE_HOME="+t.TempDir(),
	)...)

	for _, args := range [][]string{
		{"mcp", "ls"},
		{"mcp", "status"},
		{"mcp", "install", "--by", "hexokit", "linear", "--cli", "claude", "--url", "https://mcp.example.com"},
		{"mcp", "rm", "--by", "hexokit", "--cli", "claude"},
	} {
		name := "gig " + strings.Join(args, " ")
		r := startBinaryEnv(t, o, binary, args...).wait()
		if r.exit != 0 {
			t.Fatalf("%s: exit=%d stderr=%q stdout=%q", name, r.exit, r.stderr, r.stdout)
		}
		wantNoTelemetryFiles(t, f.home, name)
		f.wantNoUploader(name)
		if n := attempts.Load(); n != 0 {
			t.Errorf("%s: %d connection attempts, want none", name, n)
		}
	}
}
