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
