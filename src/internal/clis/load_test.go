package clis

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeUser(t *testing.T, root, name, body string) string {
	t.Helper()
	dir := filepath.Join(root, userDirName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name+fileExt)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoad_ShippedSetIsValid(t *testing.T) {
	s, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(s.Names(), ","); got != "agy,claude,codex,copilot,kimi,opencode,pi" {
		t.Errorf("names = %s", got)
	}
	if _, err := s.Lookup("gemini"); err == nil {
		t.Error("gemini should not be in shipped set")
	}
	if len(s.Warnings) != 0 {
		t.Errorf("warnings = %v", s.Warnings)
	}
	for _, d := range s.List() {
		if d.Source != SourceShipped || d.Prompt == "" || len(d.Start) == 0 || d.Description == "" {
			t.Errorf("%s: %+v", d.Name, d)
		}
		if d.Can.Run != (len(d.Run) > 0) {
			t.Errorf("%s: can.run = %v but run = %v", d.Name, d.Can.Run, d.Run)
		}
	}
}

func TestValidate(t *testing.T) {
	cases := []struct {
		name, body, wantErr string
	}{
		{"ok", "start: [a]\n", ""},
		{"ok extends without start", "extends: claude\n", ""},
		{"env reference", "start: [a]\nenv: { K: $OTHER_1 }\n", ""},
		{"env toggle 0", "start: [a]\nenv: { K: '0' }\n", ""},
		{"env toggle 1", "start: [a]\nenv: { K: '1' }\n", ""},
		{"env toggle true", "start: [a]\nenv: { K: 'true' }\n", ""},
		{"env toggle false", "start: [a]\nenv: { K: 'false' }\n", ""},
		{"env toggle yaml bool", "start: [a]\nenv: { K: true }\n", ""},
		{"env toggle yaml int", "start: [a]\nenv: { K: 1 }\n", ""},
		{"env mixed case bool", "start: [a]\nenv: { K: 'True' }\n", `env "K"`},
		{"env non-toggle int", "start: [a]\nenv: { K: '2' }\n", `env "K"`},
		{"env literal", "start: [a]\nenv: { K: literal }\n", `env "K"`},
		{"env empty", "start: [a]\nenv: { K: '' }\n", `env "K"`},
		{"env brace form", "start: [a]\nenv: { K: '${X}' }\n", `env "K"`},
		{"placeholder", "start: [a, '{x}']\n", "{x}"},
		{"empty braces", "start: [a, '{}']\n", "{}"},
		{"run placeholder", "start: [a]\nrun: [a, '{y}']\n", "{y}"},
		{"prompt", "start: [a]\nprompt: nope\n", "prompt"},
		{"prompt flag", "start: [a]\nprompt: 'flag:-p'\n", ""},
		{"prompt bare flag", "start: [a]\nprompt: 'flag:'\n", "prompt"},
		{"no start", "description: x\n", "start"},
		{"role name", "start: [a]\nroles: { 'bad name': { model: m } }\n", "role"},
		{"bad extends", "extends: 'a/b'\n", "extends"},
	}
	for _, c := range cases {
		r, err := decode([]byte(c.body))
		if err == nil {
			err = r.validate()
		}
		switch {
		case c.wantErr == "" && err != nil:
			t.Errorf("%s: unexpected error %v", c.name, err)
		case c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)):
			t.Errorf("%s: err = %v, want it to contain %q", c.name, err, c.wantErr)
		}
	}
}

func TestDecode_UnknownKeyAndEmptyFile(t *testing.T) {
	if _, err := decode([]byte("strat: [a]\n")); err == nil || !strings.Contains(err.Error(), "strat") {
		t.Errorf("err = %v", err)
	}
	if r, err := decode(nil); err != nil || len(r.Start) != 0 {
		t.Errorf("empty file: %+v, %v", r, err)
	}
}

func TestFlatten_MergeRules(t *testing.T) {
	root := t.TempDir()
	writeUser(t, root, "child", `description: kid
extends: claude
start: [kid, "{model}"]
env: { A: $X }
roles:
  worker: { model: wm }
  extra: { effort: low }
can: { native: false, effort: [low] }
`)
	s, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.Lookup("child")
	if err != nil {
		t.Fatal(err)
	}
	if d.Description != "kid" || d.Extends != "claude" || d.Source != SourceUser {
		t.Errorf("def = %+v", d)
	}
	if strings.Join(d.Start, " ") != "kid {model}" {
		t.Errorf("start = %v, want replaced whole", d.Start)
	}
	if len(d.Run) == 0 || d.Run[0] != "claude" {
		t.Errorf("run = %v, want inherited", d.Run)
	}
	if got := d.Roles["worker"]; got.Model != "wm" || got.Effort != "high" {
		t.Errorf("worker = %+v, want model overridden, effort inherited", got)
	}
	if got := d.Roles["session"]; got.Model != "opus" {
		t.Errorf("session = %+v, want inherited", got)
	}
	if got := d.Roles["extra"]; got.Effort != "low" {
		t.Errorf("extra = %+v", got)
	}
	if d.Can.Native || len(d.Can.Effort) != 1 || !d.Can.Run {
		t.Errorf("can = %+v, want native off, effort replaced, run kept", d.Can)
	}
	if d.Env["A"] != "$X" {
		t.Errorf("env = %v", d.Env)
	}
	if d.SkillPrefix != "/" || d.Prompt != PromptStdin {
		t.Errorf("skill_prefix %q prompt %q", d.SkillPrefix, d.Prompt)
	}
}

func TestLoad_InvalidShadowKeepsShippedAndRecordsFile(t *testing.T) {
	root := t.TempDir()
	p := writeUser(t, root, "codex", "start: []\n")
	s, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if d, err := s.Lookup("codex"); err != nil || d.Source != SourceShipped {
		t.Errorf("codex = %+v", d)
	}
	if len(s.Warnings) != 1 || !strings.Contains(s.Warnings[0], p) {
		t.Errorf("warnings = %v", s.Warnings)
	}
}

func TestLoad_CycleFallsBackToShippedForShadowingFile(t *testing.T) {
	root := t.TempDir()
	writeUser(t, root, "claude", "extends: claude\n") // wholesale override that extends itself
	s, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if d, err := s.Lookup("claude"); err != nil || d.Source != SourceShipped {
		t.Errorf("claude = %+v, want the shipped definition back", d)
	}
	if len(s.Warnings) == 0 {
		t.Error("want a cycle warning")
	}
}

func TestLookup_Messages(t *testing.T) {
	root := t.TempDir()
	p := writeUser(t, root, "broken", "start: []\n")
	s, _ := Load(root)
	_, err := s.Lookup("nope")
	if err == nil || err.Error() != `unknown CLI "nope" (known: agy, claude, codex, copilot, kimi, opencode, pi)` {
		t.Errorf("err = %v", err)
	}
	_, err = s.Lookup("broken")
	if err == nil || !strings.Contains(err.Error(), p) {
		t.Errorf("err = %v, want it to name %s", err, p)
	}
}

// --- discover (G5) ---

func TestValidate_Discover(t *testing.T) {
	cases := []struct {
		name, body, wantErr string
	}{
		{"reader acp", "start: [a]\ndiscover: { reader: acp }\n", ""},
		{"reader claude", "start: [a]\ndiscover: { reader: claude }\n", ""},
		{"reader codex", "start: [a]\ndiscover: { reader: codex }\n", ""},
		{"reader kimi", "start: [a]\ndiscover: { reader: kimi }\n", ""},
		{"reader pi", "start: [a]\ndiscover: { reader: pi }\n", ""},
		{"argv", "start: [a]\ndiscover: { argv: [mycli, models, --json] }\n", ""},
		{"explicitly none", "start: [a]\ndiscover: {}\n", ""},
		{"both keys", "start: [a]\ndiscover: { reader: codex, argv: [a] }\n", "discover"},
		{"unknown reader", "start: [a]\ndiscover: { reader: x }\n", `discover.reader "x" is not a known reader (known: acp, agy, claude, codex, kimi, pi)`},
		{"empty argv", "start: [a]\ndiscover: { argv: [] }\n", "discover.argv"},
		{"empty first element", "start: [a]\ndiscover: { argv: ['', b] }\n", "discover.argv"},
		{"placeholder in argv", "start: [a]\ndiscover: { argv: [a, '{model}'] }\n", "{model}"},
		{"braces in a later element", "start: [a]\ndiscover: { argv: [a, 'x{y}z'] }\n", "{y}"},
	}
	for _, c := range cases {
		r, err := decode([]byte(c.body))
		if err == nil {
			err = r.validate()
		}
		switch {
		case c.wantErr == "" && err != nil:
			t.Errorf("%s: unexpected error %v", c.name, err)
		case c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)):
			t.Errorf("%s: err = %v, want it to contain %q", c.name, err, c.wantErr)
		}
	}
}

func TestDecode_UnknownKeyUnderDiscover(t *testing.T) {
	if _, err := decode([]byte("start: [a]\ndiscover: { readr: codex }\n")); err == nil || !strings.Contains(err.Error(), "readr") {
		t.Errorf("err = %v, want the unknown key named", err)
	}
}

func TestLoad_InvalidDiscoverSkipsTheFileWithAWarning(t *testing.T) {
	root := t.TempDir()
	p := writeUser(t, root, "x", "start: [x]\ndiscover: { reader: codex, argv: [a] }\n")
	s, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Lookup("x"); err == nil {
		t.Error("x loaded despite setting both discover.reader and discover.argv")
	}
	if len(s.Warnings) != 1 || !strings.Contains(s.Warnings[0], p) || !strings.Contains(s.Warnings[0], "discover") {
		t.Errorf("warnings = %v, want one naming %s and discover", s.Warnings, p)
	}
}

func TestLoad_ShippedDiscover(t *testing.T) {
	s, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]*Discover{
		"claude":   {Reader: "claude"},
		"codex":    {Reader: "codex"},
		"kimi":     {Reader: "kimi"},
		"pi":       {Reader: "pi"},
		"agy":      {Reader: "agy"},
		"copilot":  {Reader: "acp"},
		"opencode": {Reader: "acp"},
	}
	for name, w := range want {
		d, err := s.Lookup(name)
		if err != nil {
			t.Fatal(err)
		}
		switch {
		case w == nil && d.Discover != nil:
			t.Errorf("%s: discover = %+v, want none", name, d.Discover)
		case w != nil && (d.Discover == nil || d.Discover.Reader != w.Reader || len(d.Discover.Argv) != 0):
			t.Errorf("%s: discover = %+v, want reader %s", name, d.Discover, w.Reader)
		}
	}
}

// --- process facts (GA Part 2) ---

func TestValidate_Process(t *testing.T) {
	cases := []struct {
		name, body, wantErr string
	}{
		{"binary only", "start: [a]\nprocess: { binary: a }\n", ""},
		{"full", "start: [a]\nprocess: { binary: a, comm: [a, a-code], host: node, version: [a, --version] }\n", ""},
		{"missing binary", "start: [a]\nprocess: { comm: [a] }\n", "process.binary"},
		{"empty binary", "start: [a]\nprocess: { binary: '' }\n", "process.binary"},
		{"binary with slash", "start: [a]\nprocess: { binary: bin/a }\n", "process.binary"},
		{"blank comm", "start: [a]\nprocess: { binary: a, comm: [''] }\n", "process.comm"},
		{"comm with slash", "start: [a]\nprocess: { binary: a, comm: [x/y] }\n", "process.comm"},
		{"comm with whitespace", "start: [a]\nprocess: { binary: a, comm: ['a b'] }\n", "process.comm"},
		{"host with slash", "start: [a]\nprocess: { binary: a, host: x/y }\n", "process.host"},
		{"empty version", "start: [a]\nprocess: { binary: a, version: [] }\n", "process.version"},
		{"empty version first", "start: [a]\nprocess: { binary: a, version: ['', --version] }\n", "process.version"},
		{"version placeholder", "start: [a]\nprocess: { binary: a, version: [a, '{x}'] }\n", "process.version"},
	}
	for _, c := range cases {
		r, err := decode([]byte(c.body))
		if err == nil {
			err = r.validate()
		}
		switch {
		case c.wantErr == "" && err != nil:
			t.Errorf("%s: unexpected error %v", c.name, err)
		case c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)):
			t.Errorf("%s: err = %v, want it to contain %q", c.name, err, c.wantErr)
		}
	}
}

func TestDecode_UnknownKeyUnderProcess(t *testing.T) {
	if _, err := decode([]byte("start: [a]\nprocess: { binary: a, argv: [x] }\n")); err == nil || !strings.Contains(err.Error(), "argv") {
		t.Errorf("err = %v, want the unknown key named", err)
	}
}

func TestFlatten_ProcessInheritanceAndReplacement(t *testing.T) {
	root := t.TempDir()
	writeUser(t, root, "inherits", "extends: claude\n")
	writeUser(t, root, "replaced", "extends: claude\nprocess: { binary: other }\n")
	writeUser(t, root, "grandchild", "extends: replaced\n")
	s, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Warnings) != 0 {
		t.Fatalf("warnings = %v", s.Warnings)
	}
	get := func(name string) *Process {
		d, err := s.Lookup(name)
		if err != nil {
			t.Fatal(err)
		}
		return d.Process
	}
	if p := get("inherits"); p == nil || p.Binary != "claude" || strings.Join(p.Comm, ",") != "claude,claude-code" {
		t.Errorf("inherits: process = %+v, want claude's", p)
	}
	if p := get("replaced"); p == nil || p.Binary != "other" || len(p.Comm) != 1 || p.Comm[0] != "other" {
		t.Errorf("replaced: process = %+v, want only the child's whole value", p)
	}
	if p := get("grandchild"); p == nil || p.Binary != "other" || p.Version[0] != "other" {
		t.Errorf("grandchild: process = %+v, want the parent's value inherited", p)
	}
}

// --- skills and screen facts (GA Part 4) ---

func TestValidate_Skills(t *testing.T) {
	cases := []struct {
		name, body, wantErr string
	}{
		{"home", "start: [a]\nskills: { dirs: ['~'] }\n", ""},
		{"home-subdir", "start: [a]\nskills: { dirs: ['~/skills'] }\n", ""},
		{"absolute", "start: [a]\nskills: { dirs: [/opt/skills] }\n", ""},
		{"env-home-default", "start: [a]\nskills: { dirs: ['${CLAUDE_CONFIG_DIR:-~/.claude}/skills'] }\n", ""},
		{"env-absolute-default", "start: [a]\nskills: { dirs: ['${XDG_CONFIG_HOME:-/etc/xdg}/opencode/skills'] }\n", ""},
		{"relative", "start: [a]\nskills: { dirs: [relative/skills] }\n", "skills.dirs"},
		{"bare-env", "start: [a]\nskills: { dirs: ['$HOME/skills'] }\n", "skills.dirs"},
		{"dollar-after-home", "start: [a]\nskills: { dirs: ['~/$SECOND/skills'] }\n", "skills.dirs"},
		{"dollar-in-default", "start: [a]\nskills: { dirs: ['${FIRST:-~/$SECOND}/skills'] }\n", "skills.dirs"},
		{"env-no-default", "start: [a]\nskills: { dirs: ['${HOME}/skills'] }\n", "skills.dirs"},
		{"env-bad-name", "start: [a]\nskills: { dirs: ['${1X:-/x}/skills'] }\n", "skills.dirs"},
		{"env-bad-default", "start: [a]\nskills: { dirs: ['${X:-relative}'] }\n", "skills.dirs"},
		{"empty-dir", "start: [a]\nskills: { dirs: [''] }\n", "skills.dirs"},
		{"second-dollar", "start: [a]\nskills: { dirs: ['${X:-/x}/$Y'] }\n", "skills.dirs"},
		{"project ok", "start: [a]\nskills: { project: [.claude/skills] }\n", ""},
		{"project absolute", "start: [a]\nskills: { project: [/abs] }\n", "skills.project"},
		{"project home", "start: [a]\nskills: { project: ['~/.x'] }\n", "skills.project"},
		{"project dotdot", "start: [a]\nskills: { project: [a/../b] }\n", "skills.project"},
		{"project env", "start: [a]\nskills: { project: ['$X/skills'] }\n", "skills.project"},
		{"project empty", "start: [a]\nskills: { project: [''] }\n", "skills.project"},
	}
	for _, c := range cases {
		r, err := decode([]byte(c.body))
		if err == nil {
			err = r.validate()
		}
		switch {
		case c.wantErr == "" && err != nil:
			t.Errorf("%s: unexpected error %v", c.name, err)
		case c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)):
			t.Errorf("%s: err = %v, want it to contain %q", c.name, err, c.wantErr)
		}
	}
}

func TestValidate_Screen(t *testing.T) {
	cases := []struct {
		name, body, wantErr string
	}{
		{"full", "start: [a]\nscreen: { composer: ['>'], layouts: [{frame: divider, glyph: '>', indent: 2, wrap_margin: 2}, {frame: opencode, indent: 2, wrap_margin: 5, placeholder_rgb: [128, 128, 128]}, {frame: divider, wrap_margin: 1, status_top: true, scroll_borders: true}], dialogs: ['Trust this project?'], walls: [{kind: login, text: 'not logged in'}], paste_chips: ['\\[Pasted #\\d+\\]'], image_chips: ['\\[Image #\\d+\\]'], popups: ['Press enter to insert'] }\n", ""},
		{"empty composer", "start: [a]\nscreen: { composer: [''] }\n", "screen.composer"},
		{"empty dialog", "start: [a]\nscreen: { dialogs: [''] }\n", "screen.dialogs[0]"},
		{"empty popup", "start: [a]\nscreen: { popups: [''] }\n", "screen.popups"},
		{"layout bad frame", "start: [a]\nscreen: { layouts: [{frame: unknown}] }\n", "screen.layouts[0].frame"},
		{"layout multi-rune glyph", "start: [a]\nscreen: { layouts: [{frame: divider, glyph: '>>'}] }\n", "screen.layouts[0].glyph"},
		{"layout glyph required on glyph frame", "start: [a]\nscreen: { layouts: [{frame: glyph}] }\n", "screen.layouts[0].glyph"},
		{"layout glyph required on codex frame", "start: [a]\nscreen: { layouts: [{frame: codex}] }\n", "screen.layouts[0].glyph"},
		{"layout glyph required on side-border frame", "start: [a]\nscreen: { layouts: [{frame: side-border}] }\n", "screen.layouts[0].glyph"},
		{"layout negative indent", "start: [a]\nscreen: { layouts: [{frame: divider, indent: -1}] }\n", "screen.layouts[0].indent"},
		{"layout negative wrap_margin", "start: [a]\nscreen: { layouts: [{frame: divider, wrap_margin: -1}] }\n", "screen.layouts[0].wrap_margin"},
		{"layout bad placeholder_rgb length", "start: [a]\nscreen: { layouts: [{frame: opencode, placeholder_rgb: [1, 2]}] }\n", "screen.layouts[0].placeholder_rgb"},
		{"layout bad placeholder_rgb range", "start: [a]\nscreen: { layouts: [{frame: opencode, placeholder_rgb: [0, 256, 0]}] }\n", "screen.layouts[0].placeholder_rgb"},
		{"wall kind", "start: [a]\nscreen: { walls: [{kind: 'bad kind', text: x}] }\n", "screen.walls"},
		{"wall text", "start: [a]\nscreen: { walls: [{kind: login, text: ''}] }\n", "screen.walls"},
		{"paste regex", "start: [a]\nscreen: { paste_chips: ['['] }\n", "screen.paste_chips[0]"},
		{"paste second regex", "start: [a]\nscreen: { paste_chips: ['ok', '('] }\n", "screen.paste_chips[1]"},
		{"image regex", "start: [a]\nscreen: { image_chips: ['('] }\n", "screen.image_chips[0]"},
	}
	for _, c := range cases {
		r, err := decode([]byte(c.body))
		if err == nil {
			err = r.validate()
		}
		switch {
		case c.wantErr == "" && err != nil:
			t.Errorf("%s: unexpected error %v", c.name, err)
		case c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)):
			t.Errorf("%s: err = %v, want it to contain %q", c.name, err, c.wantErr)
		}
	}
}

func TestFlatten_SkillsAndScreenInheritanceAndReplacement(t *testing.T) {
	root := t.TempDir()
	writeUser(t, root, "inherits", "extends: claude\n")
	writeUser(t, root, "replaced", "extends: claude\nskills: { dirs: [/s] }\nscreen: { composer: ['>'] }\n")
	s, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Warnings) != 0 {
		t.Fatalf("warnings = %v", s.Warnings)
	}
	inherits, _ := s.Lookup("inherits")
	if inherits.Skills == nil || inherits.Screen == nil {
		t.Errorf("inherits = %+v, want the parent's skills and screen", inherits)
	}
	replaced, _ := s.Lookup("replaced")
	if replaced.Skills == nil || len(replaced.Skills.Dirs) != 1 || replaced.Skills.Project != nil {
		t.Errorf("replaced skills = %+v, want only the child's dirs", replaced.Skills)
	}
	if replaced.Screen == nil || len(replaced.Screen.Composer) != 1 || replaced.Screen.PasteChips != nil {
		t.Errorf("replaced screen = %+v, want only the child's composer", replaced.Screen)
	}
}

// --- verified versions (GA Part 5) ---

func TestValidate_Verified(t *testing.T) {
	for _, tt := range []struct{ name, body, wantErr string }{
		{"version", "start: [a]\nverified: '2.1.332'\n", ""},
		{"minor", "start: [a]\nverified: '1.0'\n", ""},
		{"major", "start: [a]\nverified: '7'\n", ""},
		{"v prefix", "start: [a]\nverified: 'v1'\n", "verified"},
		{"two dots", "start: [a]\nverified: '1..2'\n", "verified"},
		{"trailing dot", "start: [a]\nverified: '1.'\n", "verified"},
		{"empty", "start: [a]\nverified: ''\n", ""},
	} {
		r, err := decode([]byte(tt.body))
		if err == nil {
			err = r.validate()
		}
		switch {
		case tt.wantErr == "" && err != nil:
			t.Errorf("%s: unexpected error %v", tt.name, err)
		case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
			t.Errorf("%s: err = %v, want it to contain %q", tt.name, err, tt.wantErr)
		}
	}
}

func TestFlatten_VerifiedChildWins(t *testing.T) {
	root := t.TempDir()
	writeUser(t, root, "inherits", "extends: claude\n")
	writeUser(t, root, "replaced", "extends: claude\nverified: '9.9.9'\n")
	s, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if d, _ := s.Lookup("inherits"); d.Verified != "2.1.352" {
		t.Errorf("inherits verified = %q, want the parent's", d.Verified)
	}
	if d, _ := s.Lookup("replaced"); d.Verified != "9.9.9" {
		t.Errorf("replaced verified = %q, want the child's", d.Verified)
	}
}

func TestFlatten_DiscoverInheritanceAndReplacement(t *testing.T) {
	root := t.TempDir()
	writeUser(t, root, "inherits", "extends: codex\n")
	writeUser(t, root, "switched-off", "extends: codex\ndiscover: {}\n")
	writeUser(t, root, "replaced", "extends: codex\ndiscover: { argv: [lister, --json] }\n")
	writeUser(t, root, "added", "extends: agy\ndiscover: { reader: kimi }\n")
	writeUser(t, root, "grandchild", "extends: replaced\n")
	s, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Warnings) != 0 {
		t.Fatalf("warnings = %v", s.Warnings)
	}
	get := func(name string) *Discover {
		d, err := s.Lookup(name)
		if err != nil {
			t.Fatal(err)
		}
		return d.Discover
	}
	if d := get("inherits"); d == nil || d.Reader != "codex" {
		t.Errorf("inherits: discover = %+v, want the parent's reader", d)
	}
	if d := get("switched-off"); d != nil {
		t.Errorf("switched-off: discover = %+v, want none (discover: {} replaces the parent's)", d)
	}
	if d := get("replaced"); d == nil || d.Reader != "" || strings.Join(d.Argv, " ") != "lister --json" {
		t.Errorf("replaced: discover = %+v, want only the child's argv, not merged with the parent's reader", d)
	}
	if d := get("added"); d == nil || d.Reader != "kimi" {
		t.Errorf("added: discover = %+v, want the child's reader over a parent with none", d)
	}
	if d := get("grandchild"); d == nil || strings.Join(d.Argv, " ") != "lister --json" {
		t.Errorf("grandchild: discover = %+v, want it inherited through two levels", d)
	}
}

// pi ships as data: argv shapes, the facts gig reports, and no role models.
func TestLoad_ShippedPi(t *testing.T) {
	s, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.Lookup("pi")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(d.Start, " "); got != "pi {approval} --model {model} --thinking {effort}" {
		t.Errorf("start = %q", got)
	}
	if got := strings.Join(d.Run, " "); got != "pi -p {approval} --model {model} --thinking {effort}" {
		t.Errorf("run = %q", got)
	}
	if d.Prompt != "stdin" || d.StartPrompt != "argument" || !d.Can.Run || d.Can.Native {
		t.Errorf("prompt %q start_prompt %q can %+v", d.Prompt, d.StartPrompt, d.Can)
	}
	if got := strings.Join(d.Can.Effort, ","); got != "off,minimal,low,medium,high,xhigh,max" {
		t.Errorf("effort = %s", got)
	}
	if d.SkillPrefix != "/skill:" || d.Verified != "1.10.0" {
		t.Errorf("skill_prefix %q verified %q", d.SkillPrefix, d.Verified)
	}
	if d.Process == nil || d.Process.Binary != "pi" || d.Process.Host != "" {
		t.Errorf("process = %+v", d.Process)
	}
	for role, entry := range d.Roles {
		if entry.Model != "" {
			t.Errorf("role %s ships model %q; pi ships none", role, entry.Model)
		}
	}
	if d.Description != "pi coding agent; uses its default model unless a preset names one" {
		t.Errorf("description = %q", d.Description)
	}
}

func TestLoad_UserGeminiStillWorks(t *testing.T) {
	root := t.TempDir()
	writeUser(t, root, "gemini", `description: "User Gemini"
start: [gemini, --yolo, -m, "{model}"]
chat:
  id: '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'
  locate: { reader: gemini }
`)
	s, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.Lookup("gemini")
	if err != nil {
		t.Fatalf("user gemini failed to load: %v", err)
	}
	if d.Source != SourceUser || d.Chat == nil || d.Chat.Locate == nil || d.Chat.Locate.Reader != ChatReaderGemini {
		t.Errorf("gemini = %+v, want user source and gemini locate reader", d)
	}
}
