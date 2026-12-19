package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestEventsExtended_LsSurfacesDisableEnvAndNewMoments(t *testing.T) {
	_, o := eventsRig(t, "claude", "codex", "kimi", "copilot", "pi", "opencode", "agy")
	r := runEnv(t, o, "events", "ls", "--json")
	if r.exit != 0 {
		t.Fatalf("exit %d: %s", r.exit, r.stderr)
	}
	rows := eventsRows(t, r)
	byCLI := map[string]map[string]any{}
	for _, row := range rows {
		byCLI[row["cli"].(string)] = row
	}
	for _, cli := range []string{"claude", "codex", "kimi", "copilot", "pi", "opencode", "agy"} {
		row := byCLI[cli]
		if row == nil {
			t.Fatalf("missing row for %s", cli)
		}
		if row["disable_env"] != "GIG_HOOKS_DISABLED" {
			t.Errorf("%s disable_env = %v, want GIG_HOOKS_DISABLED", cli, row["disable_env"])
		}
	}
	hasMoment := func(cli, want string) bool {
		for _, m := range byCLI[cli]["moments"].([]any) {
			if m.(string) == want {
				return true
			}
		}
		return false
	}
	for _, cli := range []string{"claude", "codex", "kimi", "copilot"} {
		for _, m := range []string{"compact", "subagent_start", "subagent_end"} {
			if !hasMoment(cli, m) {
				t.Errorf("%s missing moment %q", cli, m)
			}
		}
	}
	for _, cli := range []string{"pi", "opencode"} {
		if !hasMoment(cli, "compact") {
			t.Errorf("%s missing compact moment", cli)
		}
		if hasMoment(cli, "subagent_start") || hasMoment(cli, "subagent_end") {
			t.Errorf("%s should not declare subagent moments", cli)
		}
	}
	for _, m := range []string{"compact", "subagent_start", "subagent_end"} {
		if hasMoment("agy", m) {
			t.Errorf("agy should not declare %q", m)
		}
	}
}

func TestEventsExtended_ClaudeInstallStatusRmAndDisableEnvRuntime(t *testing.T) {
	f, o := eventsRig(t, "claude")
	person := `{"hooks":{"PreCompact":[{"hooks":[{"type":"command","command":"echo user-compact"}]}]}}` + "\n"
	path := writeFile(t, claudeSettings(f.home), person)

	marker := filepath.Join(t.TempDir(), "ran")
	hookScript := filepath.Join(f.bin, "markhook")
	if err := os.WriteFile(hookScript, []byte("#!/bin/sh\necho \"$1\" >> \""+marker+"\"\ncat >/dev/null\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if r := runEnv(t, o, "events", "install", "--by", "hexokit", "--cli", "claude", "--", hookScript, "{moment}"); r.exit != 0 {
		t.Fatalf("install: %s", r.stderr)
	}
	entries := nestedEntries(t, path)
	// 1 user PreCompact + 13 gig entries (9 core + PreCompact, PostCompact, SubagentStart, SubagentStop).
	if got := len(gigCommands(entries, "hexokit")); got != 13 {
		t.Fatalf("gig entries = %d, want 13", got)
	}
	if r := runEnv(t, o, "events", "status"); r.exit != 0 {
		t.Fatalf("status exit %d: %s%s", r.exit, r.stdout, r.stderr)
	}

	// Execute one of the installed commands with GIG_HOOKS_DISABLED=1 -> suppressed.
	var preCompactCmd string
	for _, e := range entries {
		if e["event"] == "PreCompact" && strings.HasSuffix(e["command"], " gig-events:hexokit") {
			preCompactCmd = e["command"]
			break
		}
	}
	if preCompactCmd == "" {
		t.Fatal("missing PreCompact gig entry")
	}
	c1 := exec.Command("/bin/sh", "-c", preCompactCmd)
	c1.Env = append(os.Environ(), "GIG_HOOKS_DISABLED=1")
	c1.Stdin = strings.NewReader(`{"session_id":"s1"}`)
	if out, err := c1.CombinedOutput(); err != nil || len(out) != 0 {
		t.Fatalf("suppressed run: err=%v out=%q", err, out)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("hook ran under GIG_HOOKS_DISABLED=1")
	}

	// Execute without GIG_HOOKS_DISABLED -> executes and passes stdin.
	c2 := exec.Command("/bin/sh", "-c", preCompactCmd)
	c2.Stdin = strings.NewReader(`{"session_id":"s1"}`)
	if out, err := c2.CombinedOutput(); err != nil || len(out) != 0 {
		t.Fatalf("enabled run: err=%v out=%q", err, out)
	}
	if got := strings.TrimSpace(readFile(t, marker)); got != "compact" {
		t.Errorf("marker = %q, want compact", got)
	}

	// rm removes all 13 while keeping user's PreCompact hook.
	if r := runEnv(t, o, "events", "rm", "--by", "hexokit", "--cli", "claude"); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	if got := len(gigCommands(nestedEntries(t, path), "hexokit")); got != 0 {
		t.Errorf("left %d gig entries after rm", got)
	}
	if !strings.Contains(readFile(t, path), "echo user-compact") {
		t.Error("rm removed user PreCompact hook")
	}
}

func TestEventsExtended_PiCompactAndDisableEnvUnderNode(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	f, o := eventsRig(t, "pi")
	dir := t.TempDir()
	rec := filepath.Join(dir, "rec")
	mkdir(t, rec)
	script := filepath.Join(dir, "hook")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nout=\"$1/$2\"; mkdir -p \"$out\"\ncat > \"$out/stdin\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if r := runEnv(t, o, "events", "install", "--by", "hexokit", "--cli", "pi", "--", script, rec, "{moment}"); r.exit != 0 {
		t.Fatalf("install: %s", r.stderr)
	}
	mjs := filepath.Join(dir, "gig-hexokit.mjs")
	if err := os.WriteFile(mjs, []byte(readFile(t, piExtensionFile(f.home, "hexokit"))), 0o644); err != nil {
		t.Fatal(err)
	}
	h := strings.ReplaceAll(`import factory from "file://EXT";`+piFakeAPI+`
await factory(pi);
await fire("session_before_compact");
await fire("session_compact");
await new Promise((r) => setTimeout(r, 600));
`, "EXT", mjs)
	hpath := filepath.Join(dir, "harness.mjs")
	if err := os.WriteFile(hpath, []byte(h), 0o644); err != nil {
		t.Fatal(err)
	}

	// Suppressed when GIG_HOOKS_DISABLED=1.
	c1 := exec.Command(node, hpath)
	c1.Env = []string{"HOME=" + dir, "PATH=/usr/bin:/bin", "GIG_HOOKS_DISABLED=1"}
	if out, err := c1.CombinedOutput(); err != nil {
		t.Fatalf("node suppressed: %v\n%s", err, out)
	}
	if entries, _ := os.ReadDir(rec); len(entries) != 0 {
		t.Errorf("pi extension fired under GIG_HOOKS_DISABLED=1: %v", entries)
	}

	// Fires when GIG_HOOKS_DISABLED is unset.
	c2 := exec.Command(node, hpath)
	c2.Env = []string{"HOME=" + dir, "PATH=/usr/bin:/bin"}
	if out, err := c2.CombinedOutput(); err != nil {
		t.Fatalf("node enabled: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(rec, "compact", "stdin")); err != nil {
		t.Errorf("pi compact moment did not fire: %v", err)
	}
}

func TestEventsExtended_OpenCodeCompactAndDisableEnvUnderNode(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	f, o := eventsRig(t, "opencode")
	dir := t.TempDir()
	rec := filepath.Join(dir, "rec")
	mkdir(t, rec)
	script := filepath.Join(dir, "hook")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nout=\"$1/$2\"; mkdir -p \"$out\"\ncat > \"$out/stdin\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if r := runEnv(t, o, "events", "install", "--by", "hexokit", "--cli", "opencode", "--", script, rec, "{moment}"); r.exit != 0 {
		t.Fatalf("install: %s", r.stderr)
	}
	mjs := filepath.Join(dir, "gig-hexokit.mjs")
	if err := os.WriteFile(mjs, []byte(readFile(t, opencodePluginFile(f.home, "hexokit"))), 0o644); err != nil {
		t.Fatal(err)
	}
	h := strings.ReplaceAll(`import plugin from "file://PLUGIN";
`+nodeFakeCtx+`
await plugin.setup(ctx);
await new Promise((r) => setTimeout(r, 50));
sessions.root1 = { parentID: undefined };
await emit({ type: "session.compaction.started", data: { sessionID: "root1" } });
await new Promise((r) => setTimeout(r, 600));
`, "PLUGIN", mjs)
	hpath := filepath.Join(dir, "harness.mjs")
	if err := os.WriteFile(hpath, []byte(h), 0o644); err != nil {
		t.Fatal(err)
	}

	// Suppressed when GIG_HOOKS_DISABLED=1.
	c1 := exec.Command(node, hpath)
	c1.Env = []string{"HOME=" + dir, "PATH=/usr/bin:/bin", "GIG_HOOKS_DISABLED=1"}
	if out, err := c1.CombinedOutput(); err != nil {
		t.Fatalf("node suppressed: %v\n%s", err, out)
	}
	if entries, _ := os.ReadDir(rec); len(entries) != 0 {
		t.Errorf("opencode plugin fired under GIG_HOOKS_DISABLED=1: %v", entries)
	}

	// Fires when GIG_HOOKS_DISABLED is unset.
	c2 := exec.Command(node, hpath)
	c2.Env = []string{"HOME=" + dir, "PATH=/usr/bin:/bin"}
	if out, err := c2.CombinedOutput(); err != nil {
		t.Fatalf("node enabled: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(readFile(t, filepath.Join(rec, "compact", "stdin"))); !reflect.DeepEqual(got, `{"session_id":"root1"}`) {
		t.Errorf("opencode compact stdin = %q", got)
	}
}
