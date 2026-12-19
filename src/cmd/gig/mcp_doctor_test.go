package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDoctor_MCPRowOK(t *testing.T) {
	f, o := mcpRig(t, "claude")
	f.agent("linear-mcp")

	if r := runEnv(t, o, "mcp", "install", "--by", "hexokit", "linear", "--cli", "claude", "--", "linear-mcp"); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	r := runEnv(t, o, "doctor", "--json")
	if r.exit != 0 {
		t.Fatalf("doctor exit = %d: %s", r.exit, r.stderr)
	}
	status, detail, ok := eventsDoctorCheck(t, r, "mcp:claude")
	if !ok {
		t.Fatal("doctor lacks mcp:claude")
	}
	if status != "ok" || !strings.Contains(detail, "hexokit/linear current") {
		t.Errorf("mcp:claude = %s %q, want ok and hexokit/linear current", status, detail)
	}
}

func TestDoctor_MCPRowWarnsOnStaleAndDanglingAndNeverFails(t *testing.T) {
	f, o := mcpRig(t, "claude")
	f.agent("linear-mcp")

	if r := runEnv(t, o, "mcp", "install", "--by", "hexokit", "linear", "--cli", "claude", "--", "linear-mcp"); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	// Make entry stale by editing config on disk
	path := filepath.Join(f.home, ".claude.json")
	body := readFile(t, path)
	if err := os.WriteFile(path, []byte(strings.Replace(body, "linear-mcp", "other-mcp", 1)), 0o600); err != nil {
		t.Fatal(err)
	}

	r := runEnv(t, o, "doctor", "--json")
	if r.exit != 0 {
		t.Fatalf("doctor must exit 0 on a stale mcp row, got %d", r.exit)
	}
	status, detail, ok := eventsDoctorCheck(t, r, "mcp:claude")
	if !ok || status != "warn" {
		t.Fatalf("mcp:claude = %s %q (present %v), want warn", status, detail, ok)
	}
	if !strings.Contains(detail, "hexokit/linear") || !strings.Contains(detail, "gig mcp status") {
		t.Errorf("warn detail = %q, want entry name and status hint", detail)
	}
}

func TestDoctor_NoMCPRowWithoutEntries(t *testing.T) {
	_, o := mcpRig(t, "claude")
	r := runEnv(t, o, "doctor", "--json")
	if _, _, ok := eventsDoctorCheck(t, r, "mcp:claude"); ok {
		t.Error("doctor must not add an mcp row for an installed CLI with no marked entries")
	}
}
