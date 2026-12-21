package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

type eventsDoctorJSON struct {
	Result struct {
		Checks []struct {
			Name   string `json:"name"`
			Status string `json:"status"`
			Detail string `json:"detail"`
		} `json:"checks"`
	} `json:"result"`
}

func eventsDoctorCheck(t *testing.T, r result, name string) (string, string, bool) {
	t.Helper()
	var doc eventsDoctorJSON
	if err := json.Unmarshal([]byte(r.stdout), &doc); err != nil {
		t.Fatalf("doctor --json: %v\n%s", err, r.stdout)
	}
	for _, c := range doc.Result.Checks {
		if c.Name == name {
			return c.Status, c.Detail, true
		}
	}
	return "", "", false
}

func TestDoctor_EventsRowOK(t *testing.T) {
	f, o := eventsRig(t, "claude")
	if r := runEnv(t, o, installArgs("--cli", "claude")...); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	r := runEnv(t, o, "doctor", "--json")
	if r.exit != 0 {
		t.Fatalf("doctor exit = %d: %s", r.exit, r.stderr)
	}
	status, detail, ok := eventsDoctorCheck(t, r, "events:claude")
	if !ok {
		t.Fatal("doctor lacks events:claude")
	}
	if status != "ok" || !strings.Contains(detail, "hexokit current") {
		t.Errorf("events:claude = %s %q, want ok and hexokit current", status, detail)
	}
	_ = f
}

func TestDoctor_EventsRowWarnsAndNeverFails(t *testing.T) {
	f, o := eventsRig(t, "claude")
	if r := runEnv(t, o, installArgs("--cli", "claude")...); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	path := claudeSettings(f.home)
	body := readFile(t, path)
	if err := os.WriteFile(path, []byte(strings.Replace(body, "'session_start'", "'bogus'", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	r := runEnv(t, o, "doctor", "--json")
	if r.exit != 0 {
		t.Fatalf("doctor must exit 0 on a stale events row, got %d", r.exit)
	}
	status, detail, ok := eventsDoctorCheck(t, r, "events:claude")
	if !ok || status != "warn" {
		t.Fatalf("events:claude = %s %q (present %v), want warn", status, detail, ok)
	}
	if !strings.Contains(detail, "hexokit") || !strings.Contains(detail, "gig events status") {
		t.Errorf("warn detail = %q, want the tool and the status hint", detail)
	}
}

func TestDoctor_NoEventsRowWithoutEntries(t *testing.T) {
	_, o := eventsRig(t, "claude")
	r := runEnv(t, o, "doctor", "--json")
	if _, _, ok := eventsDoctorCheck(t, r, "events:claude"); ok {
		t.Error("doctor must not add an events row for an installed CLI with no marked entries")
	}
}

func TestEvents_HelpDump(t *testing.T) {
	r := run(t, "help-dump")
	if r.exit != 0 {
		t.Fatalf("exit %d", r.exit)
	}
	var doc struct {
		Root struct {
			Commands []struct {
				Name     string   `json:"name"`
				Aliases  []string `json:"aliases"`
				Commands []struct {
					Name string `json:"name"`
				} `json:"commands"`
			} `json:"commands"`
		} `json:"root"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &doc); err != nil {
		t.Fatal(err)
	}
	foundHooks := false
	for _, cmd := range doc.Root.Commands {
		if cmd.Name == "events" {
			t.Error("help-dump must not list `events` as a separate top-level command")
		}
		if cmd.Name != "hooks" {
			continue
		}
		foundHooks = true
		if len(cmd.Aliases) != 1 || cmd.Aliases[0] != "events" {
			t.Errorf("help-dump hooks aliases = %v, want [events]", cmd.Aliases)
		}
		have := map[string]bool{}
		for _, sub := range cmd.Commands {
			have[sub.Name] = true
		}
		for _, want := range []string{"ls", "install", "rm", "status"} {
			if !have[want] {
				t.Errorf("help-dump hooks lacks %q", want)
			}
		}
	}
	if !foundHooks {
		t.Error("help-dump tree lacks hooks")
	}
}
