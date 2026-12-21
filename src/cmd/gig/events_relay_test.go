package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type relayStatusResult struct {
	CLIs        []map[string]any `json:"clis"`
	Subscribers []struct {
		Tool     string   `json:"tool"`
		Argv     []string `json:"argv"`
		Moments  []string `json:"moments"`
		CLIs     []string `json:"clis"`
		Runnable bool     `json:"runnable"`
		Detail   string   `json:"detail"`
	} `json:"subscribers"`
}

func decodeRelayStatus(t *testing.T, r result) relayStatusResult {
	t.Helper()
	var env eventsEnvelope
	if err := json.Unmarshal([]byte(r.stdout), &env); err != nil {
		t.Fatalf("status --json not valid JSON: %v\nstdout=%s\nstderr=%s", err, r.stdout, r.stderr)
	}
	if env.Schema != 1 {
		t.Errorf("schema = %d, want 1", env.Schema)
	}
	var res relayStatusResult
	if err := json.Unmarshal(env.Result, &res); err != nil {
		t.Fatalf("status result not {clis, subscribers}: %v\nresult=%s", err, env.Result)
	}
	return res
}

func TestHooksSubscribeAndUnsubscribe(t *testing.T) {
	f, o := eventsRig(t, "claude")

	// Subscribe before `gig hooks install` has run: exit 0, writes only subscribers.d/hexokit.yaml,
	// touches zero agent CLI config files, reports hooks_installed: false.
	r := runEnv(t, o, "hooks", "subscribe", "--by", "hexokit", "--moments", "turn_start,idle", "--cli", "claude", "--json", "--", "xk", "agent", "hook", "--gig-event")
	if r.exit != 0 {
		t.Fatalf("subscribe exit = %d, stderr=%q, stdout=%q", r.exit, r.stderr, r.stdout)
	}
	if _, err := os.Stat(claudeSettings(f.home)); !os.IsNotExist(err) {
		t.Fatalf("subscribe must never create/modify agent CLI configs, found %s", claudeSettings(f.home))
	}
	subPath := filepath.Join(f.home, ".config", "gig", "subscribers.d", "hexokit.yaml")
	if _, err := os.Stat(subPath); err != nil {
		t.Fatalf("subscriber file missing at %s: %v", subPath, err)
	}
	got := eventsJSON(t, r)
	if got["by"] != "hexokit" || got["path"] != subPath || got["hooks_installed"] != false {
		t.Errorf("subscribe JSON = %v", got)
	}
	if !reflect.DeepEqual(got["moments"], []any{"turn_start", "idle"}) {
		t.Errorf("moments = %v, want [turn_start, idle]", got["moments"])
	}
	if !reflect.DeepEqual(got["clis"], []any{"claude"}) {
		t.Errorf("clis = %v, want [claude]", got["clis"])
	}

	// Human mode prints helpful note to stderr when gig relay hooks are not installed.
	rHuman := runEnv(t, o, "hooks", "subscribe", "--by", "hexokit", "--", "xk", "agent", "hook", "{custom}")
	if rHuman.exit != 0 {
		t.Fatalf("subscribe human exit = %d, stderr=%q", rHuman.exit, rHuman.stderr)
	}
	if !strings.Contains(rHuman.stderr, "gig hooks install") {
		t.Errorf("subscribe human stderr = %q, want hint mentioning 'gig hooks install'", rHuman.stderr)
	}

	// When events.d/gig.yaml exists, hooks_installed is true and stderr has no missing-relay note.
	writeFile(t, filepath.Join(f.home, ".config", "gig", "events.d", "gig.yaml"), "argv:\n  - gig\n  - hooks\n  - emit\n")
	rInstalled := runEnv(t, o, "hooks", "subscribe", "--by", "hexokit", "--json", "--", "xk", "agent", "hook")
	if rInstalled.exit != 0 {
		t.Fatalf("subscribe installed exit = %d, stderr=%q", rInstalled.exit, rInstalled.stderr)
	}
	if got := eventsJSON(t, rInstalled); got["hooks_installed"] != true {
		t.Errorf("hooks_installed = %v, want true", got["hooks_installed"])
	}
	if strings.Contains(rInstalled.stderr, "not installed") {
		t.Errorf("unexpected not-installed note on stderr: %q", rInstalled.stderr)
	}

	// Unsubscribe removes subscribers.d/hexokit.yaml and exits 0; second run exits 1.
	u1 := runEnv(t, o, "hooks", "unsubscribe", "--by", "hexokit", "--json")
	if u1.exit != 0 {
		t.Fatalf("unsubscribe exit = %d, stderr=%q", u1.exit, u1.stderr)
	}
	u1JSON := eventsJSON(t, u1)
	if u1JSON["by"] != "hexokit" || u1JSON["removed"] != true || u1JSON["path"] != subPath {
		t.Errorf("unsubscribe JSON = %v", u1JSON)
	}
	if _, err := os.Stat(subPath); !os.IsNotExist(err) {
		t.Errorf("subscriber file still exists after unsubscribe: %v", err)
	}
	u2 := runEnv(t, o, "hooks", "unsubscribe", "--by", "hexokit")
	if u2.exit != 1 {
		t.Errorf("second unsubscribe exit = %d, want 1", u2.exit)
	}
}

func TestHooksSubscribeAndUnsubscribe_Validation(t *testing.T) {
	_, o := eventsRig(t, "claude")

	usageCases := [][]string{
		{"hooks", "subscribe", "--", "xk"},                                       // missing --by
		{"hooks", "subscribe", "--by", "gig", "--", "xk"},                        // --by gig forbidden
		{"hooks", "subscribe", "--by", "../bad", "--", "xk"},                     // invalid tool name
		{"hooks", "subscribe", "--by", "hexokit"},                                // missing --
		{"hooks", "subscribe", "--by", "hexokit", "--"},                          // empty argv
		{"hooks", "subscribe", "--by", "hexokit", "--", ""},                      // empty argv[0]
		{"hooks", "subscribe", "--by", "hexokit", "extra", "--", "xk"},           // positional before --
		{"hooks", "subscribe", "--by", "hexokit", "--", "xk", "bad\narg"},        // control char
		{"hooks", "subscribe", "--by", "hexokit", "--moments", "bogus", "--", "xk"},
		{"hooks", "subscribe", "--by", "hexokit", "--moments", "idle,", "--", "xk"},
		{"hooks", "unsubscribe"},
		{"hooks", "unsubscribe", "--by", "gig"},
		{"hooks", "unsubscribe", "--by", "../bad"},
	}
	for _, args := range usageCases {
		r := runEnv(t, o, args...)
		if r.exit != 2 {
			t.Errorf("%v exit = %d, want 2 (stderr=%q)", args, r.exit, r.stderr)
		}
	}

	// Unknown --cli exits 1 with suggestion.
	r := runEnv(t, o, "hooks", "subscribe", "--by", "hexokit", "--cli", "claud", "--", "xk")
	if r.exit != 1 {
		t.Fatalf("unknown --cli exit = %d, want 1", r.exit)
	}
	if !strings.Contains(r.stderr, "claude") {
		t.Errorf("unknown --cli stderr = %q, want near-miss suggestion for claude", r.stderr)
	}
}

func TestHooksStatusSubscribersAndDoctorChecks(t *testing.T) {
	f, o := eventsRig(t, "claude")

	// Empty status --json returns non-null clis and subscribers arrays.
	emptyRes := decodeRelayStatus(t, runEnv(t, o, "hooks", "status", "--json"))
	if emptyRes.CLIs == nil || emptyRes.Subscribers == nil {
		t.Fatalf("clis/subscribers must be non-null JSON arrays: %+v", emptyRes)
	}

	// Create one runnable subscriber binary and one missing binary.
	hookBin := filepath.Join(f.bin, "xk")
	writeFile(t, hookBin, "#!/bin/sh\nexit 0\n")
	if err := os.Chmod(hookBin, 0o755); err != nil {
		t.Fatal(err)
	}
	if r := runEnv(t, o, "hooks", "subscribe", "--by", "hexokit", "--moments", "idle,turn_start", "--", "xk", "agent", "hook"); r.exit != 0 {
		t.Fatalf("subscribe hexokit: %s", r.stderr)
	}

	// Doctor warns when subscriber exists while gig relay hooks are not installed.
	docWarnNoRelay := runEnv(t, o, "doctor", "--json")
	if docWarnNoRelay.exit != 0 {
		t.Fatalf("doctor exit = %d, want 0 (hook-sub is non-fatal)", docWarnNoRelay.exit)
	}
	st, detail, ok := eventsDoctorCheck(t, docWarnNoRelay, "hook-sub:hexokit")
	if !ok || st != "warn" || !strings.Contains(detail, "gig hooks install") {
		t.Errorf("hook-sub:hexokit without relay = (%v, %s, %q), want warn mentioning gig hooks install", ok, st, detail)
	}

	// Status with runnable subscriber exits 0 even if relay isn't installed yet (subscriber itself is runnable).
	stRunnable := runEnv(t, o, "hooks", "status", "--json")
	if stRunnable.exit != 0 {
		t.Fatalf("status exit = %d, want 0: %s", stRunnable.exit, stRunnable.stderr)
	}
	res1 := decodeRelayStatus(t, stRunnable)
	if len(res1.Subscribers) != 1 || res1.Subscribers[0].Tool != "hexokit" || !res1.Subscribers[0].Runnable {
		t.Fatalf("subscribers = %+v", res1.Subscribers)
	}
	if !reflect.DeepEqual(res1.Subscribers[0].Moments, []string{"turn_start", "idle"}) {
		t.Errorf("subscriber moments = %v, want canonical [turn_start, idle]", res1.Subscribers[0].Moments)
	}

	// Text status renders Subscribers section.
	stText := runEnv(t, o, "hooks", "status")
	if stText.exit != 0 || !strings.Contains(stText.stdout, "Subscribers") || !strings.Contains(stText.stdout, "hexokit") || !strings.Contains(stText.stdout, "runnable") {
		t.Errorf("text status = exit %d stdout=%q", stText.exit, stText.stdout)
	}

	// Simulate gig relay installed -> doctor hook-sub:hexokit becomes ok.
	writeFile(t, filepath.Join(f.home, ".config", "gig", "events.d", "gig.yaml"), "argv:\n  - gig\n  - hooks\n  - emit\n")
	docOK := runEnv(t, o, "doctor", "--json")
	if docOK.exit != 0 {
		t.Fatalf("doctor exit = %d", docOK.exit)
	}
	st, detail, ok = eventsDoctorCheck(t, docOK, "hook-sub:hexokit")
	if !ok || st != "ok" || !strings.Contains(detail, "runnable") {
		t.Errorf("hook-sub:hexokit with relay = (%v, %s, %q), want ok", ok, st, detail)
	}

	// Add dangling subscriber -> status exits 1, text shows dangling, doctor warns (still exit 0).
	if r := runEnv(t, o, "hooks", "subscribe", "--by", "broken", "--", "missing-sub-binary-xyz"); r.exit != 0 {
		t.Fatalf("subscribe broken: %s", r.stderr)
	}
	stDangling := runEnv(t, o, "hooks", "status", "--json")
	if stDangling.exit != 1 {
		t.Fatalf("status with dangling subscriber exit = %d, want 1", stDangling.exit)
	}
	res2 := decodeRelayStatus(t, stDangling)
	if len(res2.Subscribers) != 2 || res2.Subscribers[0].Tool != "broken" || res2.Subscribers[0].Runnable {
		t.Errorf("dangling subscribers = %+v", res2.Subscribers)
	}
	stDanglingText := runEnv(t, o, "hooks", "status")
	if stDanglingText.exit != 1 || !strings.Contains(stDanglingText.stdout, "dangling") {
		t.Errorf("text status dangling = exit %d stdout=%q", stDanglingText.exit, stDanglingText.stdout)
	}

	docDangling := runEnv(t, o, "doctor", "--json")
	if docDangling.exit != 0 {
		t.Fatalf("doctor with dangling subscriber exit = %d, want 0", docDangling.exit)
	}
	st, detail, ok = eventsDoctorCheck(t, docDangling, "hook-sub:broken")
	if !ok || st != "warn" || !strings.Contains(detail, "missing-sub-binary-xyz") {
		t.Errorf("hook-sub:broken = (%v, %s, %q), want warn naming binary", ok, st, detail)
	}
}

func TestHooksSubscribeCompletions(t *testing.T) {
	_, o := eventsRig(t, "claude")
	rMoments := runEnv(t, o, "__complete", "hooks", "subscribe", "--moments", "")
	if rMoments.exit != 0 || !strings.Contains(rMoments.stdout, "turn_start") || !strings.Contains(rMoments.stdout, "subagent_end") {
		t.Errorf("moments completion = exit %d stdout=%q", rMoments.exit, rMoments.stdout)
	}
	rCLI := runEnv(t, o, "__complete", "hooks", "subscribe", "--cli", "")
	if rCLI.exit != 0 || !strings.Contains(rCLI.stdout, "claude") {
		t.Errorf("cli completion = exit %d stdout=%q", rCLI.exit, rCLI.stdout)
	}
}

func TestHooksInstallDefaultRelayAndRm(t *testing.T) {
	allCLIs := []string{"agy", "claude", "codex", "copilot", "kimi", "opencode", "pi"}
	f, o := eventsRig(t, allCLIs...)

	// Create a symlink named `gig` in f.bin pointing to gigBinary, and run it by
	// name (`gig`) so ResolveGigBinary preserves the symlink path.
	gigLink := filepath.Join(f.bin, "gig")
	if err := os.Symlink(gigBinary, gigLink); err != nil {
		t.Fatal(err)
	}
	r := startBinaryEnv(t, o, gigLink, "hooks", "install", "--json").wait()
	if r.exit != 0 {
		t.Fatalf("bare install exit = %d, stderr=%q, stdout=%q", r.exit, r.stderr, r.stdout)
	}
	got := eventsJSON(t, r)
	if got["by"] != "gig" {
		t.Errorf("by = %v, want gig", got["by"])
	}
	argv, _ := got["argv"].([]any)
	wantArgv := []any{gigLink, "hooks", "emit", "--cli", "{cli}", "--moment", "{moment}"}
	if !reflect.DeepEqual(argv, wantArgv) {
		t.Errorf("argv = %v, want %v (symlink preserved)", argv, wantArgv)
	}

	// Verify events.d/gig.yaml exists and claude settings has gig-events:gig.
	gigRecPath := filepath.Join(f.home, ".config", "gig", "events.d", "gig.yaml")
	if _, err := os.Stat(gigRecPath); err != nil {
		t.Fatalf("events.d/gig.yaml missing: %v", err)
	}
	entries := nestedEntries(t, claudeSettings(f.home))
	if len(gigCommands(entries, "gig")) == 0 {
		t.Fatalf("claude settings missing gig-events:gig entries")
	}
	if !strings.Contains(readFile(t, codexConfig(f.home)), "codex_hooks = true") {
		t.Error("codex config.toml missing codex_hooks = true")
	}

	// Status reports current and exits 0.
	st := runEnv(t, o, "hooks", "status", "--json")
	if st.exit != 0 {
		t.Fatalf("status after bare install exit = %d: %s", st.exit, st.stdout)
	}

	// Bare `gig hooks rm` defaults to `--by gig` and cleans up everything.
	rm := runEnv(t, o, "hooks", "rm", "--json")
	if rm.exit != 0 {
		t.Fatalf("bare rm exit = %d, stderr=%q", rm.exit, rm.stderr)
	}
	rmJSON := eventsJSON(t, rm)
	if rmJSON["by"] != "gig" || rmJSON["record_removed"] != true {
		t.Errorf("bare rm JSON = %v", rmJSON)
	}
	if _, err := os.Stat(gigRecPath); !os.IsNotExist(err) {
		t.Errorf("events.d/gig.yaml still exists after bare rm")
	}
	if _, err := os.Stat(codexConfig(f.home)); err == nil {
		if strings.Contains(readFile(t, codexConfig(f.home)), "codex_hooks") {
			t.Errorf("codex config.toml still has codex_hooks after bare rm")
		}
	}
}

func TestHooksInstallAdoptAndCodexOwnershipTransfer(t *testing.T) {
	f, o := eventsRig(t, "claude", "codex")
	writeFile(t, codexConfig(f.home), "[model]\nname = \"gpt-6\"\n")

	// Install legacy hexokit hooks into claude, codex, and an uninstalled kimi config.
	if r := runEnv(t, o, "hooks", "install", "--by", "hexokit", "--cli", "claude", "--cli", "codex", "--cli", "kimi", "--", "xk", "agent", "hook", "{cli}", "{moment}"); r.exit != 0 {
		t.Fatalf("legacy install exit = %d: %s", r.exit, r.stderr)
	}
	legacyRec := filepath.Join(f.home, ".config", "gig", "events.d", "hexokit.yaml")
	if !strings.Contains(readFile(t, legacyRec), "codex_config_enabled: true") {
		t.Fatalf("legacy record missing codex_config_enabled: true")
	}

	// Dry-run adopt touches nothing.
	dry := runEnv(t, o, "hooks", "install", "--adopt", "hexokit", "--dry-run", "--json")
	if dry.exit != 0 {
		t.Fatalf("dry-run adopt exit = %d: %s", dry.exit, dry.stderr)
	}
	if _, err := os.Stat(legacyRec); err != nil {
		t.Fatalf("dry-run deleted legacy record: %v", err)
	}
	if len(gigCommands(nestedEntries(t, claudeSettings(f.home)), "hexokit")) == 0 {
		t.Error("dry-run removed hexokit hooks")
	}

	// Partial adopt (--cli claude) keeps events.d/hexokit.yaml.
	part := runEnv(t, o, "hooks", "install", "--adopt", "hexokit", "--cli", "claude", "--json")
	if part.exit != 0 {
		t.Fatalf("partial adopt exit = %d: %s", part.exit, part.stderr)
	}
	if _, err := os.Stat(legacyRec); err != nil {
		t.Fatalf("partial --cli adopt must keep legacy record: %v", err)
	}

	// Full adopt (no --cli) removes legacy hexokit across claude, codex, AND uninstalled kimi,
	// transfers codex_config_enabled ownership to events.d/gig.yaml without dropping codex_hooks,
	// and deletes events.d/hexokit.yaml.
	full := runEnv(t, o, "hooks", "install", "--adopt", "hexokit", "--json")
	if full.exit != 0 {
		t.Fatalf("full adopt exit = %d: %s%s", full.exit, full.stdout, full.stderr)
	}
	fullJSON := eventsJSON(t, full)
	if !reflect.DeepEqual(fullJSON["adopted"], []any{"hexokit"}) {
		t.Errorf("adopted = %v, want [hexokit]", fullJSON["adopted"])
	}
	if _, err := os.Stat(legacyRec); !os.IsNotExist(err) {
		t.Errorf("legacy record %s still exists after full adopt", legacyRec)
	}
	if len(gigCommands(nestedEntries(t, claudeSettings(f.home)), "hexokit")) != 0 {
		t.Error("claude still has gig-events:hexokit after adopt")
	}
	if len(gigCommands(nestedEntries(t, claudeSettings(f.home)), "gig")) == 0 {
		t.Error("claude missing gig-events:gig after adopt")
	}
	if len(gigCommands(nestedEntries(t, codexHooks(f.home)), "hexokit")) != 0 {
		t.Error("codex still has gig-events:hexokit after adopt")
	}
	if kimiBody := readFile(t, filepath.Join(f.home, ".kimi-code", "config.toml")); strings.Contains(kimiBody, "gig-events:hexokit") {
		t.Errorf("uninstalled kimi still has gig-events:hexokit after full adopt:\n%s", kimiBody)
	}
	if !strings.Contains(readFile(t, codexConfig(f.home)), "codex_hooks = true") {
		t.Error("codex config.toml lost codex_hooks = true during adopt")
	}
	gigRec := readFile(t, filepath.Join(f.home, ".config", "gig", "events.d", "gig.yaml"))
	if !strings.Contains(gigRec, "codex_config_enabled: true") {
		t.Errorf("events.d/gig.yaml did not receive codex_config_enabled ownership:\n%s", gigRec)
	}

	// Bare `gig hooks rm` now reverts codex/config.toml cleanly.
	if rm := runEnv(t, o, "hooks", "rm"); rm.exit != 0 {
		t.Fatalf("rm after adopt exit = %d: %s", rm.exit, rm.stderr)
	}
	if got := readFile(t, codexConfig(f.home)); strings.Contains(got, "codex_hooks") || !strings.Contains(got, "gpt-6") {
		t.Errorf("codex config.toml after rm = %q", got)
	}
}

func TestHooksInstallAndRm_UsageGuards(t *testing.T) {
	_, o := eventsRig(t, "claude")
	badCases := [][]string{
		{"hooks", "install", "--by", "hexokit"},                                 // --by without --
		{"hooks", "install", "--", "xk"},                                        // -- without --by
		{"hooks", "install", "--by", "gig", "--", "xk"},                         // --by gig in legacy mode
		{"hooks", "install", "--by", "hexokit", "--adopt", "other", "--", "xk"}, // --adopt in legacy mode
		{"hooks", "install", "--adopt", "gig"},                                  // --adopt gig
		{"hooks", "install", "--adopt", "../bad"},                               // invalid adopt tool
		{"hooks", "install", "--adopt", ""},                                     // empty adopt tool
		{"hooks", "install", "stray-arg"},                                       // positional arg without --
		{"hooks", "rm", "--by", ""},                                             // explicit empty --by
	}
	for _, args := range badCases {
		r := runEnv(t, o, args...)
		if r.exit != 2 {
			t.Errorf("%v exit = %d, want 2 (stderr=%q)", args, r.exit, r.stderr)
		}
	}

	// Legacy direct mode via `gig events install --by ...` keeps working.
	leg := runEnv(t, o, "events", "install", "--by", "custom", "--cli", "claude", "--", "my-hook", "{moment}")
	if leg.exit != 0 {
		t.Fatalf("legacy install exit = %d: %s", leg.exit, leg.stderr)
	}
}

func TestHooksEmit_NormalizationFanOutIsolationAndNeverFail(t *testing.T) {
	f, o := eventsRig(t, "claude")

	// Emit is hidden from `gig hooks --help`.
	help := runEnv(t, o, "hooks", "--help")
	if strings.Contains(help.stdout, "\n  emit ") {
		t.Errorf("emit must be hidden from `gig hooks --help`:\n%s", help.stdout)
	}

	// Healthy subscriber captures normalized stdin and $TMUX_PANE.
	outDir := t.TempDir()
	healthyOut := filepath.Join(outDir, "healthy.json")
	healthyEnv := filepath.Join(outDir, "healthy.env")
	healthyScript := writeFile(t, filepath.Join(f.bin, "sub-healthy"), "#!/bin/sh\n/bin/cat > \""+healthyOut+"\"\nprintf '%s' \"$TMUX_PANE\" > \""+healthyEnv+"\"\n")
	if err := os.Chmod(healthyScript, 0o755); err != nil {
		t.Fatal(err)
	}
	if r := runEnv(t, o, "hooks", "subscribe", "--by", "healthy", "--moments", "tool_start,idle", "--cli", "claude", "--", healthyScript); r.exit != 0 {
		t.Fatal(r.stderr)
	}

	// Filtered-out subscriber (only codex) must NOT run on claude events.
	codexMarker := filepath.Join(outDir, "codex-ran")
	codexScript := writeFile(t, filepath.Join(f.bin, "sub-codex"), "#!/bin/sh\n: > \""+codexMarker+"\"\n")
	if err := os.Chmod(codexScript, 0o755); err != nil {
		t.Fatal(err)
	}
	if r := runEnv(t, o, "hooks", "subscribe", "--by", "codexonly", "--cli", "codex", "--", codexScript); r.exit != 0 {
		t.Fatal(r.stderr)
	}

	// Missing subscriber + failing subscriber + hanging subscriber (killed at 5s timeout).
	if r := runEnv(t, o, "hooks", "subscribe", "--by", "missing", "--", "no-such-binary-xyz"); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	failingScript := writeFile(t, filepath.Join(f.bin, "sub-fail"), "#!/bin/sh\necho 'SUBSCRIBER_NOISE' >&2\nexit 9\n")
	if err := os.Chmod(failingScript, 0o755); err != nil {
		t.Fatal(err)
	}
	if r := runEnv(t, o, "hooks", "subscribe", "--by", "failing", "--", failingScript); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	hangScript := writeFile(t, filepath.Join(f.bin, "sub-hang"), "#!/bin/sh\n/bin/sleep 30\n")
	if err := os.Chmod(hangScript, 0o755); err != nil {
		t.Fatal(err)
	}
	if r := runEnv(t, o, "hooks", "subscribe", "--by", "hanging", "--", hangScript); r.exit != 0 {
		t.Fatal(r.stderr)
	}

	// Run emit with $TMUX_PANE=%42 and unknown flags, and spawn it under a fake
	// `claude` parent process so the ancestor PID walk resolves the parent PID!
	oEmit := o
	oEmit.env = append(append([]string{}, o.env...), "TMUX_PANE=%42")
	claudeLauncher := writeFile(t, filepath.Join(f.bin, "claude"),
		"#!/bin/sh\n"+
			"printf '{\"session_id\":\"6f1c2a9e-0000-4000-8000-000000000001\",\"source\":\"startup\",\"secret\":\"SECRET_HOOK_TOKEN_XYZ\"}' | "+
			"\""+gigBinary+"\" hooks emit --cli claude --moment tool_start --unknown-flag foo\n"+
			"exit $?\n")
	if err := os.Chmod(claudeLauncher, 0o755); err != nil {
		t.Fatal(err)
	}
	p := startBinaryEnv(t, oEmit, claudeLauncher)
	wantParentPID := p.pid()
	res := p.wait()
	if res.exit != 0 || res.stdout != "" || res.stderr != "" {
		t.Fatalf("emit via claude parent: exit=%d stdout=%q stderr=%q, want 0 and empty stdio", res.exit, res.stdout, res.stderr)
	}

	gotBytes, err := os.ReadFile(healthyOut)
	if err != nil {
		t.Fatalf("healthy subscriber output missing: %v", err)
	}
	var got struct {
		Schema    int            `json:"schema"`
		CLI       string         `json:"cli"`
		Moment    string         `json:"moment"`
		SessionID string         `json:"session_id"`
		Chat      string         `json:"chat"`
		Source    string         `json:"source"`
		PID       *int           `json:"pid"`
		Raw       map[string]any `json:"raw"`
	}
	if err := json.Unmarshal(gotBytes, &got); err != nil {
		t.Fatalf("healthy subscriber JSON invalid: %v\n%s", err, gotBytes)
	}
	if got.Schema != 1 || got.CLI != "claude" || got.Moment != "tool_start" || got.Chat != "claude:6f1c2a9e-0000-4000-8000-000000000001" {
		t.Errorf("normalized event = %+v", got)
	}
	if got.PID == nil || *got.PID != wantParentPID {
		t.Errorf("pid = %v, want parent claude pid %d", got.PID, wantParentPID)
	}
	if envPane := readFile(t, healthyEnv); envPane != "%42" {
		t.Errorf("TMUX_PANE = %q, want %%42", envPane)
	}
	if _, err := os.Stat(codexMarker); !os.IsNotExist(err) {
		t.Error("codex-only subscriber ran on claude event")
	}

	// Never-fail & zero-leak checks: missing $HOME, malformed JSON stdin, missing flag value.
	oNoHome := o
	oNoHome.noHome = true
	oNoHome.stdin = "SECRET_RAW_STDIN_LEAK_CHECK"
	if r := runEnv(t, oNoHome, "hooks", "emit", "--cli"); r.exit != 0 || r.stdout != "" || r.stderr != "" {
		t.Errorf("emit without HOME / bad flag: exit=%d stdout=%q stderr=%q", r.exit, r.stdout, r.stderr)
	}
	oLeak := o
	oLeak.stdin = "SECRET_RAW_STDIN_LEAK_CHECK {{not json"
	if r := runEnv(t, oLeak, "hooks", "emit", "--cli", "claude", "--moment", "idle", "--bogus"); r.exit != 0 || r.stdout != "" || r.stderr != "" {
		t.Errorf("emit invalid JSON: exit=%d stdout=%q stderr=%q", r.exit, r.stdout, r.stderr)
	}
}
