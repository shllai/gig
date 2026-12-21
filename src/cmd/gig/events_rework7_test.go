package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// eventsWholeFileDir is the configured directory a whole-file installer writes
// its own file into.
func eventsWholeFileDir(home, cli string) string {
	switch cli {
	case "copilot":
		return filepath.Join(home, ".copilot", "hooks")
	case "opencode":
		return filepath.Join(home, ".config", "opencode", "plugins")
	case "pi":
		return filepath.Join(home, ".pi", "agent", "extensions")
	}
	return ""
}

// TestEventsClaude_RefusesARegularFileFollowedByMoreComponents: a path that
// climbs through a regular file (`file/..`, `file/sub`) is ENOTDIR for the
// kernel but names another file when collapsed lexically. install must refuse
// it, leaving the collapsed file untouched.
func TestEventsClaude_RefusesARegularFileFollowedByMoreComponents(t *testing.T) {
	for _, pathExpr := range []string{
		"~/plain-file/../claude-settings.json",
		"~/plain-file/sub/claude-settings.json",
	} {
		t.Run(pathExpr, func(t *testing.T) {
			f, o := eventsRig(t, "claude")
			collapsed := filepath.Join(f.home, "claude-settings.json")
			const personal = `{"hooks": {}}` + "\n"
			writeFile(t, collapsed, personal)
			writeFile(t, filepath.Join(f.home, "plain-file"), "not a directory\n")
			writeCLI(t, f.home, "myclaude", "extends: claude\nstart: [claude]\nevents:\n  path: \""+pathExpr+"\"\n")

			r := runEnv(t, o, installArgs("--cli", "myclaude")...)
			if r.exit != 1 {
				t.Fatalf("exit = %d, want 1 (a regular file followed by more components must be refused): %s%s", r.exit, r.stdout, r.stderr)
			}
			if after := readFile(t, collapsed); after != personal {
				t.Errorf("the write reached a file the read never saw:\n%s", after)
			}
		})
	}
}

// TestEvents_RmKeepsASymlinkedWholeFileDirectory: removing the last managed file
// through a symlinked directory must not prune the link's target; the person's
// link stays valid.
func TestEvents_RmKeepsASymlinkedWholeFileDirectory(t *testing.T) {
	for _, cli := range []string{"copilot", "opencode", "pi"} {
		t.Run(cli, func(t *testing.T) {
			f, o := eventsRig(t, cli)
			realDir := t.TempDir() // empty but for gig's own file
			configured := eventsWholeFileDir(f.home, cli)
			mkdir(t, filepath.Dir(configured))
			if err := os.Symlink(realDir, configured); err != nil {
				t.Fatal(err)
			}
			name := "gig-hexokit.json"
			if cli == "opencode" || cli == "pi" {
				name = "gig-hexokit.js"
			}
			if r := runEnv(t, o, installArgs("--cli", cli)...); r.exit != 0 {
				t.Fatalf("install exit = %d: %s%s", r.exit, r.stdout, r.stderr)
			}
			if _, err := os.Stat(filepath.Join(realDir, name)); err != nil {
				t.Fatalf("the file was not written through the symlink: %v", err)
			}
			if r := runEnv(t, o, "events", "rm", "--by", "hexokit", "--cli", cli); r.exit != 0 {
				t.Fatalf("rm exit = %d: %s%s", r.exit, r.stdout, r.stderr)
			}
			if _, err := os.Stat(filepath.Join(realDir, name)); !os.IsNotExist(err) {
				t.Error("the owned file was not removed")
			}
			if info, err := os.Lstat(configured); err != nil || info.Mode()&os.ModeSymlink == 0 {
				t.Fatalf("the symlinked directory was unlinked: %v", err)
			}
			if _, err := os.Stat(configured); err != nil {
				t.Errorf("the person's symlinked directory was left dangling: %v", err)
			}
		})
	}
}

// TestEvents_StatusAndDoctorSurviveADirectoryResolutionError: a directory that
// cannot be resolved (a symlink loop) is a file-level problem row for that CLI
// only; the snapshot and doctor keep reporting every other CLI.
func TestEvents_StatusAndDoctorSurviveADirectoryResolutionError(t *testing.T) {
	f, o := eventsRig(t, "claude", "copilot")
	if r := runEnv(t, o, installArgs("--cli", "claude")...); r.exit != 0 {
		t.Fatalf("install exit = %d: %s%s", r.exit, r.stdout, r.stderr)
	}
	hooksDir := filepath.Join(f.home, ".copilot", "hooks")
	mkdir(t, filepath.Dir(hooksDir))
	if err := os.Symlink(hooksDir, hooksDir); err != nil {
		t.Fatal(err)
	}

	s := runEnv(t, o, "events", "status", "--json")
	if s.exit != 1 {
		t.Fatalf("status exit = %d, want 1: %s%s", s.exit, s.stdout, s.stderr)
	}
	rows := eventsRows(t, s)
	var claudeOK, copilotProblem bool
	for _, row := range rows {
		switch row["cli"] {
		case "claude":
			if row["present"] == true && row["current"] == true {
				claudeOK = true
			}
		case "copilot":
			if detail, _ := row["detail"].(string); detail != "" {
				copilotProblem = true
			}
		}
	}
	if !claudeOK {
		t.Errorf("the healthy Claude row must survive another CLI's resolution error: %v", rows)
	}
	if !copilotProblem {
		t.Errorf("the directory resolution error must be a file-level row: %v", rows)
	}

	d := runEnv(t, o, "doctor", "--json")
	if d.exit != 0 {
		t.Fatalf("doctor exit = %d, want 0: %s%s", d.exit, d.stdout, d.stderr)
	}
	if status, _, ok := eventsDoctorCheck(t, d, "hooks:claude"); !ok || status != "ok" {
		t.Errorf("doctor hooks:claude = %q (present %v), want ok", status, ok)
	}
}

// TestEventsKimi_AcceptsAMultilineStringEndingInQuotes: a multiline string may
// close with four or five quotes (its content ends in one or two). Those configs
// are valid and must install and rm normally.
func TestEventsKimi_AcceptsAMultilineStringEndingInQuotes(t *testing.T) {
	for _, c := range []struct{ name, decl string }{
		{"basic four", `note = """a quote: """"`},
		{"basic five", `note = """two quotes: ` + strings.Repeat(`"`, 5)},
		{"literal four", `note = '''a quote: ''''`},
		{"literal five", `note = '''two quotes: ` + strings.Repeat(`'`, 5)},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, o := eventsRig(t, "kimi")
			body := c.decl + "\nkeep = 1\n"
			path := writeFile(t, kimiConfig(f.home), body)

			if r := runEnv(t, o, installArgs("--cli", "kimi")...); r.exit != 0 {
				t.Fatalf("install exit = %d, want 0: %s%s", r.exit, r.stdout, r.stderr)
			}
			after := readFile(t, path)
			if !strings.Contains(after, "gig-events:hexokit") {
				t.Errorf("install wrote no block:\n%s", after)
			}
			if !strings.Contains(after, c.decl) {
				t.Errorf("install altered a valid multiline string:\n%s", after)
			}
			if r := runEnv(t, o, "events", "rm", "--by", "hexokit", "--cli", "kimi"); r.exit != 0 {
				t.Fatalf("rm exit = %d: %s%s", r.exit, r.stdout, r.stderr)
			}
			if restored := readFile(t, path); restored != body {
				t.Errorf("rm did not restore the file exactly:\n%q\nwant\n%q", restored, body)
			}
		})
	}
}

// TestEventsLs_OverCapConfigIsStillFound: found reports existence, independent of
// reading the contents, so a config over the read cap is found with its problem
// in detail.
func TestEventsLs_OverCapConfigIsStillFound(t *testing.T) {
	f, o := eventsRig(t, "claude")
	writeFile(t, claudeSettings(f.home), strings.Repeat(" ", (4<<20)+1))
	r := runEnv(t, o, "events", "ls", "claude", "--json")
	if r.exit != 0 {
		t.Fatalf("ls exit = %d: %s%s", r.exit, r.stdout, r.stderr)
	}
	rows := eventsRows(t, r)
	if len(rows) != 1 {
		t.Fatalf("ls rows = %v", rows)
	}
	if rows[0]["found"] != true {
		t.Errorf("an existing over-cap config must report found: %v", rows[0])
	}
}
