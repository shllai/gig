package main

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type skillsRow struct {
	CLI     string   `json:"cli"`
	Dirs    []string `json:"dirs"`
	Project []string `json:"project"`
}

type skillsEnvelope struct {
	Schema   int          `json:"schema"`
	Result   []skillsRow  `json:"result"`
	Warnings []string     `json:"warnings"`
	Error    *envelopeErr `json:"error"`
}

type envelopeErr struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// skillsRig puts fake `claude` and `codex` on a PATH that holds nothing else,
// so only those two definitions are installed. A later PATH entry replaces the
// inherited one (os/exec keeps the last value for a repeated variable).
func skillsRig(t *testing.T) (*fakeEnv, opts) {
	t.Helper()
	f := newFake(t)
	f.agent("claude")
	f.agent("codex")
	return f, opts{home: f.home, env: []string{"PATH=" + f.bin, "GIG_FAKE_REC=" + f.rec}}
}

func skillsJSON(t *testing.T, o opts, args ...string) (skillsEnvelope, result) {
	t.Helper()
	r := runEnv(t, o, append([]string{"skills", "dirs"}, append(args, "--json")...)...)
	var env skillsEnvelope
	if err := json.Unmarshal([]byte(r.stdout), &env); err != nil {
		t.Fatalf("skills dirs --json: stdout is not JSON: %v\n%s", err, r.stdout)
	}
	if r.exit == 0 {
		if env.Schema != 1 {
			t.Errorf("schema = %d, want 1", env.Schema)
		}
	}
	return env, r
}

func skillsRowOf(t *testing.T, env skillsEnvelope, cli string) *skillsRow {
	t.Helper()
	for i := range env.Result {
		if env.Result[i].CLI == cli {
			return &env.Result[i]
		}
	}
	return nil
}

func TestSkillsDirs_ListsInstalledCLIsOnly(t *testing.T) {
	f, o := skillsRig(t)
	env, r := skillsJSON(t, o)
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	var got []string
	for _, row := range env.Result {
		got = append(got, row.CLI)
	}
	if !reflect.DeepEqual(got, []string{"claude", "codex"}) {
		t.Fatalf("rows = %v, want claude and codex only (installed, in clis order)", got)
	}
	claude := skillsRowOf(t, env, "claude")
	if want := []string{filepath.Join(f.home, ".claude", "skills")}; !reflect.DeepEqual(claude.Dirs, want) {
		t.Errorf("claude dirs = %v, want %v", claude.Dirs, want)
	}
	if want := []string{".claude/skills"}; !reflect.DeepEqual(claude.Project, want) {
		t.Errorf("claude project = %v, want %v", claude.Project, want)
	}
	codex := skillsRowOf(t, env, "codex")
	wantDirs := []string{filepath.Join(f.home, ".codex", "skills"), filepath.Join(f.home, ".agents", "skills")}
	if !reflect.DeepEqual(codex.Dirs, wantDirs) {
		t.Errorf("codex dirs = %v, want %v", codex.Dirs, wantDirs)
	}
	if want := []string{".agents/skills"}; !reflect.DeepEqual(codex.Project, want) {
		t.Errorf("codex project = %v, want %v", codex.Project, want)
	}
}

func TestSkillsDirs_ExpandsTheCLIsHomeVariableAtCallTime(t *testing.T) {
	_, o := skillsRig(t)
	o.env = append(o.env, "CODEX_HOME=/x")
	env, r := skillsJSON(t, o, "codex")
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	if row := skillsRowOf(t, env, "codex"); row == nil || len(row.Dirs) == 0 || row.Dirs[0] != "/x/skills" {
		t.Errorf("CODEX_HOME=/x: dirs = %v, want /x/skills first", row)
	}
	// An empty variable falls back to the default, ~/.codex.
	o.env = append(o.env, "CODEX_HOME=")
	env, _ = skillsJSON(t, o, "codex")
	if row := skillsRowOf(t, env, "codex"); row == nil || row.Dirs[0] != filepath.Join(o.home, ".codex", "skills") {
		t.Errorf("CODEX_HOME empty: dirs = %v, want ~/.codex/skills", row)
	}
	// A relative override is not a usable absolute home: fall back to the
	// default, so every user row stays absolute.
	o.env = append(o.env, "CODEX_HOME=relative/path")
	env, _ = skillsJSON(t, o, "codex")
	row := skillsRowOf(t, env, "codex")
	if row == nil || row.Dirs[0] != filepath.Join(o.home, ".codex", "skills") {
		t.Errorf("CODEX_HOME relative: dirs = %v, want the ~/.codex default", row)
	}
	for _, dir := range row.Dirs {
		if !filepath.IsAbs(dir) {
			t.Errorf("user dir %q is not absolute", dir)
		}
	}
}

// A relative $HOME cannot produce an absolute user path, so expansion fails
// with the same class of error as an unset $HOME rather than emitting a
// relative row.
func TestSkillsDirs_RelativeHomeIsAnError(t *testing.T) {
	o := opts{home: "relative-home"}
	r := runEnv(t, o, "skills", "dirs", "claude", "--json")
	if r.exit != 1 || !strings.Contains(r.stderr, "$HOME") || !strings.Contains(r.stderr, "not absolute") {
		t.Errorf("relative HOME: exit %d, stderr %q; want exit 1 naming an absolute $HOME", r.exit, r.stderr)
	}
	// An absolute override needs no ~ expansion and is still listed.
	o.env = []string{"CLAUDE_CONFIG_DIR=/x"}
	env, r := skillsJSON(t, o, "claude")
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("absolute override under relative HOME: exit %d, stderr %q", r.exit, r.stderr)
	}
	if row := skillsRowOf(t, env, "claude"); row == nil || row.Dirs[0] != "/x/skills" {
		t.Errorf("claude dirs = %+v, want /x/skills", row)
	}
}

// A near-miss clause belongs to an unknown-name error, not to a path-expansion
// error for a name that does exist.
func TestSkillsDirs_SuggestsOnlyForAnUnknownName(t *testing.T) {
	parent := t.TempDir()
	home := filepath.Join(parent, "home")
	writeCLI(t, home, "codex2", "description: c2\nstart: [codex2]\n")
	// A relative $HOME makes codex's ~ expansion fail, although codex exists.
	o := opts{home: "home", dir: parent}
	r := runEnv(t, o, "skills", "dirs", "codex", "--json")
	if r.exit != 1 || !strings.Contains(r.stderr, "not absolute") {
		t.Fatalf("known name with a relative HOME: exit %d, stderr %q", r.exit, r.stderr)
	}
	if strings.Contains(r.stderr, "did you mean") {
		t.Errorf("stderr = %q; a path-expansion error must not suggest a name", r.stderr)
	}
	// An unknown name still gets its near miss.
	r = runEnv(t, o, "skills", "dirs", "codxe", "--json")
	if r.exit != 1 || !strings.Contains(r.stderr, `unknown CLI "codxe"`) || !strings.Contains(r.stderr, `did you mean "codex"?`) {
		t.Errorf("unknown name: exit %d, stderr %q; want the near-miss suggestion", r.exit, r.stderr)
	}
}

func TestSkillsDirs_NamedCLIAndErrors(t *testing.T) {
	_, o := skillsRig(t)
	// opencode is not installed here, but naming it is an explicit ask.
	env, r := skillsJSON(t, o, "opencode")
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("named uninstalled opencode: exit %d, stderr %q", r.exit, r.stderr)
	}
	if row := skillsRowOf(t, env, "opencode"); row == nil || len(row.Dirs) == 0 || len(row.Project) == 0 {
		t.Errorf("opencode row = %+v, want its skills directories", row)
	}

	env, r = skillsJSON(t, o, "nosuch")
	if r.exit != 1 || env.Error == nil || !strings.Contains(env.Error.Message, `unknown CLI "nosuch"`) {
		t.Errorf("unknown CLI: exit %d, error %+v", r.exit, env.Error)
	}
	// An explicitly empty argument is a lookup of an unknown CLI, not the
	// no-argument form that lists every installed CLI.
	env, r = skillsJSON(t, o, "")
	if r.exit != 1 || env.Error == nil || !strings.Contains(env.Error.Message, `unknown CLI ""`) {
		t.Errorf("empty CLI argument: exit %d, error %+v; want an unknown-CLI error", r.exit, env.Error)
	}
	// A near miss gets the same suggestion other commands give.
	r = runEnv(t, o, "skills", "dirs", "codxe")
	if r.exit != 1 || !strings.Contains(r.stderr, `unknown CLI "codxe"`) || !strings.Contains(r.stderr, `did you mean "codex"?`) {
		t.Errorf("near-miss CLI: exit %d, stderr %q; want an unknown-CLI error suggesting codex", r.exit, r.stderr)
	}
	if r := runEnv(t, o, "skills", "dirs", "a", "b"); r.exit != 2 || r.stderr == "" {
		t.Errorf("two positionals: exit %d, stderr %q; want exit 2", r.exit, r.stderr)
	}
}

func TestSkillsDirs_HumanTable(t *testing.T) {
	f, o := skillsRig(t)
	r := runEnv(t, o, "skills", "dirs")
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	lines := strings.Split(strings.TrimRight(r.stdout, "\n"), "\n")
	if len(lines) != 6 {
		t.Fatalf("want a header and five rows, got %d:\n%s", len(lines), r.stdout)
	}
	if !reflect.DeepEqual(strings.Fields(lines[0]), []string{"CLI", "SCOPE", "DIR"}) {
		t.Fatalf("header = %q", lines[0])
	}
	want := []string{
		"claude user " + filepath.Join(f.home, ".claude", "skills"),
		"claude project .claude/skills",
		"codex user " + filepath.Join(f.home, ".codex", "skills"),
		"codex user " + filepath.Join(f.home, ".agents", "skills"),
		"codex project .agents/skills",
	}
	for i, row := range want {
		if !strings.Contains(strings.Join(strings.Fields(lines[i+1]), " "), row) {
			t.Errorf("row %d = %q, want %q", i+1, lines[i+1], row)
		}
	}
}

func TestSkillsDirs_HumanTableEscapesControls(t *testing.T) {
	home := t.TempDir()
	writeCLI(t, home, "odd", "description: odd\nstart: [odd]\nskills: { dirs: [\"/tmp/a\\nb\"] }\n")
	human := runEnv(t, opts{home: home}, "skills", "dirs", "odd")
	if human.exit != 0 || human.stderr != "" {
		t.Fatalf("exit %d, stderr %q", human.exit, human.stderr)
	}
	lines := strings.Split(strings.TrimRight(human.stdout, "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("a control character must not add a line: %d lines:\n%s", len(lines), human.stdout)
	}
	if !strings.Contains(lines[1], `/tmp/a\nb`) {
		t.Errorf("DIR cell = %q, want the control escaped as \\n", lines[1])
	}
	env, _ := skillsJSON(t, opts{home: home}, "odd")
	if row := skillsRowOf(t, env, "odd"); row == nil || row.Dirs[0] != "/tmp/a\nb" {
		t.Errorf("JSON dirs = %v, want the raw bytes", row)
	}
}

func TestSkillsDirs_UserOverridesShow(t *testing.T) {
	home := t.TempDir()
	writeCLI(t, home, "mine", `description: mine
start: [mine]
skills: { dirs: ["/opt/skills"], project: [local/skills] }
screen: { composer: [">"], paste_chips: ['\[Pasted\]'] }
`)
	env, r := skillsJSON(t, opts{home: home}, "mine")
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	row := skillsRowOf(t, env, "mine")
	if row == nil || !reflect.DeepEqual(row.Dirs, []string{"/opt/skills"}) || !reflect.DeepEqual(row.Project, []string{"local/skills"}) {
		t.Errorf("mine row = %+v, want the user's skills", row)
	}
	show := clisShowJSON(t, opts{home: home}, "mine")
	for _, key := range []string{"skills", "screen"} {
		if raw, ok := show[key]; !ok || jsonEmpty(raw) {
			t.Errorf("clis show mine --json lacks %s: %v", key, show)
		}
	}
}

func TestSkills_ScreenInvalidFilesAreSkippedWithTheFieldNamed(t *testing.T) {
	cases := []struct{ name, body, wantInWarning string }{
		{"relative-dir", "skills: { dirs: [relative/skills] }", "skills.dirs"},
		{"bare-env", "skills: { dirs: ['$NAME/skills'] }", "skills.dirs"},
		{"dollar-after-home", "skills: { dirs: ['~/$SECOND/skills'] }", "skills.dirs"},
		{"dollar-in-default", "skills: { dirs: ['${FIRST:-~/$SECOND}/skills'] }", "skills.dirs"},
		{"absent-default", "skills: { dirs: ['${HOME}/skills'] }", "skills.dirs"},
		{"bad-default", "skills: { dirs: ['${X:-relative}'] }", "skills.dirs"},
		{"dotdot-project", "skills: { project: [../up] }", "skills.project"},
		{"absolute-project", "skills: { project: [/abs] }", "skills.project"},
		{"home-project", "skills: { project: ['~/x'] }", "skills.project"},
		{"env-project", "skills: { project: ['$X/skills'] }", "skills.project"},
		{"empty-composer", "screen: { composer: [''] }", "screen.composer"},
		{"empty-dialog", "screen: { dialogs: [''] }", "screen.dialogs[0]"},
		{"bad-layout-frame", "screen: { layouts: [{ frame: nope }] }", "screen.layouts[0].frame"},
		{"bad-layout-glyph", "screen: { layouts: [{ frame: glyph }] }", "screen.layouts[0].glyph"},
		{"empty-popup", "screen: { popups: [''] }", "screen.popups"},
		{"bad-wall-kind", "screen: { walls: [{ kind: 'bad kind', text: x }] }", "screen.walls"},
		{"empty-wall-text", "screen: { walls: [{ kind: login, text: '' }] }", "screen.walls"},
		{"bad-paste-regex", "screen: { paste_chips: ['['] }", "screen.paste_chips[0]"},
		{"bad-image-regex", "screen: { image_chips: ['('] }", "screen.image_chips[0]"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			home := t.TempDir()
			path := writeCLI(t, home, c.name, "description: x\nstart: [x]\n"+c.body+"\n")
			env, r := skillsJSON(t, opts{home: home})
			if skillsRowOf(t, env, c.name) != nil {
				t.Errorf("%s was listed although its definition is invalid", c.name)
			}
			if !strings.Contains(r.stderr, "warning:") || !strings.Contains(r.stderr, path) || !strings.Contains(r.stderr, c.wantInWarning) {
				t.Errorf("stderr = %q, want a warning naming %s and %q", r.stderr, path, c.wantInWarning)
			}
		})
	}
}

func TestSkillsDirs_CompletesCLINames(t *testing.T) {
	_, o := skillsRig(t)
	checkCompletion(t, o, []string{"agy", "claude", "codex", "copilot", "kimi", "opencode", "pi"}, ":4", "skills", "dirs", "")
	checkCompletion(t, o, []string{"codex", "copilot"}, ":4", "skills", "dirs", "co")
}

func TestSkillsDirs_HelpDump(t *testing.T) {
	r := run(t, "help-dump")
	if r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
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
		if cmd.Name == "skills" {
			for _, sub := range cmd.Commands {
				if sub.Name == "dirs" {
					return
				}
			}
		}
	}
	t.Errorf("help-dump tree lacks skills dirs: %s", r.stdout)
}
