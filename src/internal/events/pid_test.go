package events

import (
	"testing"

	"github.com/sahil87/gig/internal/clis"
)

func TestResolveAncestorPID(t *testing.T) {
	tree := map[int]procInfo{
		100: {ppid: 90, comm: "sh", cmdline: []string{"/bin/sh", "-c", "gig hooks emit"}},
		90:  {ppid: 80, comm: "claude-code", cmdline: []string{"claude-code"}},
		80:  {ppid: 70, comm: "node", cmdline: []string{"node", "/usr/local/bin/gemini", "--yolo"}},
		70:  {ppid: 60, comm: "MainThread", cmdline: []string{"/opt/bin/codex", "--model", "gpt-6"}},
		60:  {ppid: 50, comm: "zsh", cmdline: []string{"-zsh"}},
		50:  {ppid: 40, comm: "tmux", cmdline: []string{"tmux"}},
		40:  {ppid: 1, comm: "agy", cmdline: []string{"agy"}},
	}
	read := func(pid int) (procInfo, bool) {
		info, ok := tree[pid]
		return info, ok
	}

	// Matches comm alias at depth 2.
	claudeProc := &clis.Process{Binary: "claude", Comm: []string{"claude", "claude-code"}}
	if got := resolveAncestorPID(100, claudeProc, read); got == nil || *got != 90 {
		t.Errorf("claude pid = %v, want 90", got)
	}

	// Matches host interpreter rule at depth 3.
	geminiProc := &clis.Process{Binary: "gemini", Comm: []string{"gemini"}, Host: "node"}
	if got := resolveAncestorPID(100, geminiProc, read); got == nil || *got != 80 {
		t.Errorf("gemini host pid = %v, want 80", got)
	}

	// Does not match host interpreter when cmdline[1] basename differs.
	otherNodeProc := &clis.Process{Binary: "pi", Comm: []string{"pi"}, Host: "node"}
	if got := resolveAncestorPID(100, otherNodeProc, read); got != nil {
		t.Errorf("other node proc pid = %v, want nil", got)
	}

	// Matches cmdline[0] basename when comm differs (depth 4).
	codexProc := &clis.Process{Binary: "codex", Comm: []string{"codex"}}
	if got := resolveAncestorPID(100, codexProc, read); got == nil || *got != 70 {
		t.Errorf("codex cmdline[0] pid = %v, want 70", got)
	}

	// Depth limit is 6 ancestors (100, 90, 80, 70, 60, 50 -> depth 7 is pid 40 -> nil).
	agyProc := &clis.Process{Binary: "agy", Comm: []string{"agy", "antigravity"}}
	if got := resolveAncestorPID(100, agyProc, read); got != nil {
		t.Errorf("agy at depth 7 pid = %v, want nil", got)
	}

	// Within 6 ancestors starting at 90 (90, 80, 70, 60, 50, 40 -> depth 6 -> matches 40).
	if got := resolveAncestorPID(90, agyProc, read); got == nil || *got != 40 {
		t.Errorf("agy at depth 6 pid = %v, want 40", got)
	}

	// Nil process returns nil; cycle terminates without looping.
	if got := resolveAncestorPID(100, nil, read); got != nil {
		t.Errorf("nil proc = %v, want nil", got)
	}
	cyclic := func(pid int) (procInfo, bool) {
		return procInfo{ppid: pid, comm: "sh"}, true
	}
	if got := resolveAncestorPID(200, claudeProc, cyclic); got != nil {
		t.Errorf("cyclic pid = %v, want nil", got)
	}
}

func TestParseProcStat(t *testing.T) {
	stat := "48123 (my (weird) proc) S 48100 48100 48100 0 -1 4194304 100 0 0 0 1 0 0 0 20 0 1 0 12345 0 0 18446744073709551615 0 0 0 0 0 0 0 0 0 0 0 0 17 0 0 0 0 0 0"
	ppid, comm, ok := parseProcStat(stat)
	if !ok || ppid != 48100 || comm != "my (weird) proc" {
		t.Errorf("parseProcStat = (%d, %q, %v), want (48100, %q, true)", ppid, comm, ok, "my (weird) proc")
	}
}
