package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// gigBinary is the compiled binary under test, built once by TestMain.
var gigBinary string

const runUsage = "gig run [role] [prompt] [-- args...] [flags]"

func TestMain(m *testing.M) {
	// Keep telemetry off in the parent. Only the telemetry helper clears
	// this in its child process with a local endpoint and temporary HOME.
	os.Setenv("DO_NOT_TRACK", "1")
	if os.Getenv(helperEndpointEnv) != "" {
		// The telemetry helper runs gig in this child and needs no build.
		os.Exit(m.Run())
	}
	tmpDir, err := os.MkdirTemp("", "gig-test-bin-*")
	if err != nil {
		fmt.Fprintf(os.Stderr, "cannot create temp dir: %v\n", err)
		os.Exit(1)
	}
	gigBinary = filepath.Join(tmpDir, "gig")
	build := exec.Command("go", "build", "-o", gigBinary, ".")
	build.Stderr = os.Stderr
	if err := build.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "cannot build gig binary: %v\n", err)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(tmpDir)
	os.Exit(code)
}

type result struct {
	stdout, stderr string
	exit           int
}

// opts controls the environment one gig invocation runs in. The zero value
// gives a fresh empty HOME, a clean minimal environment and a temp working
// directory; no test ever sees the caller's real HOME or ~/.config/gig/.
type opts struct {
	home      string   // HOME for the process; default: a fresh t.TempDir()
	noHome    bool     // leave HOME unset entirely
	env       []string // extra KEY=VALUE entries
	dir       string   // working directory; default: a fresh t.TempDir()
	stdin     string
	stdinFile *os.File // stdin from this file (e.g. a pipe) instead of the string
	path      string   // directories searched first on PATH (the real PATH follows)
}

// commandTimeout bounds every invocation, so a gig that wrongly waits on
// stdin or a child fails the test instead of hanging it.
const commandTimeout = 30 * time.Second

// proc is one running gig process.
type proc struct {
	t         *testing.T
	args      []string
	cmd       *exec.Cmd
	out, errb *bytes.Buffer
}

// startEnv starts the built binary under o without waiting for it.
func startEnv(t *testing.T, o opts, args ...string) *proc {
	t.Helper()
	return startBinaryEnv(t, o, gigBinary, args...)
}

func startBinaryEnv(t *testing.T, o opts, binary string, args ...string) *proc {
	t.Helper()
	if o.home == "" && !o.noHome {
		o.home = t.TempDir()
	}
	if o.dir == "" {
		o.dir = t.TempDir()
	}
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.WaitDelay = time.Second
	cmd.Dir = o.dir
	pathEnv := os.Getenv("PATH")
	if o.path != "" {
		pathEnv = o.path + string(os.PathListSeparator) + pathEnv
	}
	cmd.Env = []string{"PATH=" + pathEnv, "NO_COLOR=1"}
	if !o.noHome {
		cmd.Env = append(cmd.Env, "HOME="+o.home)
	}
	cmd.Env = append(cmd.Env, o.env...)
	if o.stdinFile != nil {
		cmd.Stdin = o.stdinFile
	} else {
		cmd.Stdin = strings.NewReader(o.stdin)
	}
	p := &proc{t: t, args: args, cmd: cmd, out: &bytes.Buffer{}, errb: &bytes.Buffer{}}
	cmd.Stdout, cmd.Stderr = p.out, p.errb
	if err := cmd.Start(); err != nil {
		t.Fatalf("starting gig %v: %v", args, err)
	}
	return p
}

// pid is the process id gig was started with.
func (p *proc) pid() int { return p.cmd.Process.Pid }

// wait waits for the process and captures stdout, stderr and the exit code.
func (p *proc) wait() result {
	p.t.Helper()
	exit := 0
	if err := p.cmd.Wait(); err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			p.t.Fatalf("running gig %v: %v", p.args, err)
		}
		exit = ee.ExitCode()
	}
	return result{p.out.String(), p.errb.String(), exit}
}

// runEnv runs the built binary under o and captures stdout, stderr and exit.
func runEnv(t *testing.T, o opts, args ...string) result {
	t.Helper()
	return startEnv(t, o, args...).wait()
}

func runFromRemovedWorkingDirectory(t *testing.T, o opts, args ...string) result {
	t.Helper()
	o.dir = t.TempDir()
	// Enter the directory while it exists. The child removes it before exec.
	shellArgs := []string{"-c", `rmdir "$1" || exit; shift; exec "$@"`, "remove-cwd", o.dir, gigBinary}
	return startBinaryEnv(t, o, "/bin/sh", append(shellArgs, args...)...).wait()
}

// run runs gig with an empty temp HOME.
func run(t *testing.T, args ...string) result {
	t.Helper()
	return runEnv(t, opts{}, args...)
}

// mkdir creates dir (and parents), failing the test on error.
func mkdir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
}

// writeCLI writes <home>/.config/gig/clis/<name>.yaml and returns its path.
func writeCLI(t *testing.T, home, name, body string) string {
	t.Helper()
	dir := filepath.Join(home, ".config", "gig", "clis")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name+".yaml")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// writeUserGemini writes a user-supplied gemini.yaml under <home>/.config/gig/clis/
// for tests exercising gemini-specific reader/events behavior after retiring the
// shipped definition.
func writeUserGemini(t *testing.T, home string) string {
	t.Helper()
	return writeCLI(t, home, "gemini", `description: "Gemini CLI; uses its default model unless a preset names one"
start: [gemini, --yolo, -m, "{model}"]
run: [gemini, --yolo, -m, "{model}"]
prompt: "flag:-p"
can: { run: true, native: false }
skill_prefix: "/"
process: { binary: gemini, host: node }
skills:
  dirs: ["~/.gemini/skills", "~/.agents/skills"]
  project: [.gemini/skills, .agents/skills]
chat:
  id: '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'
  locate: { reader: gemini }
events:
  installer: { reader: nested-json }
  path: "~/.gemini/settings.json"
  moments:
    session_start: [{ event: SessionStart }]
    turn_start:    [{ event: BeforeAgent }]
    tool_start:    [{ event: BeforeTool }]
    tool_end:      [{ event: AfterTool }]
    waiting:       [{ event: Notification, matcher: ToolPermission }]
    idle:          [{ event: AfterAgent }]
    session_end:   [{ event: SessionEnd }]
  payload: { chat_field: session_id }
`)
}

// writeFile writes body to path, creating parent directories, and returns path.
func writeFile(t *testing.T, path, body string) string {
	t.Helper()
	mkdir(t, filepath.Dir(path))
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// presetPath is where a user preset lives under home.
func presetPath(home, name string) string {
	return filepath.Join(home, ".config", "gig", "presets", name+".yaml")
}

// configPath is the machine default file under home.
func configPath(home string) string {
	return filepath.Join(home, ".config", "gig", "config.yaml")
}

// writePreset writes <home>/.config/gig/presets/<name>.yaml and returns its path.
func writePreset(t *testing.T, home, name, body string) string {
	t.Helper()
	return writeFile(t, presetPath(home, name), body)
}

// writeConfig writes <home>/.config/gig/config.yaml and returns its path.
func writeConfig(t *testing.T, home, body string) string {
	t.Helper()
	return writeFile(t, configPath(home), body)
}

// gitRepo returns a fresh temp directory that is a git top level (it holds a
// .git directory). The path is symlink-resolved, so it equals what the binary
// sees as its working directory.
func gitRepo(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mkdir(t, filepath.Join(dir, ".git"))
	return dir
}

// readFile returns the contents of path, failing the test when unreadable.
func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

type snapshotFile struct {
	mode fs.FileMode
	mod  time.Time
	data string
}

// snapshotFiles records each entry under root, including empty directories.
// Modification times detect rewrites that leave the contents unchanged.
func snapshotFiles(t *testing.T, root string) map[string]snapshotFile {
	t.Helper()
	files := map[string]snapshotFile{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if path == root && os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		entry := snapshotFile{mode: info.Mode(), mod: info.ModTime()}
		if !d.IsDir() {
			entry.data = readFile(t, path)
		}
		files[path] = entry
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// exists reports whether path exists.
func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// The version standard: exit 0, stdout only, first line `gig version <v>`.
func TestVersion_Shape(t *testing.T) {
	r := run(t, "--version")
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	first := strings.SplitN(r.stdout, "\n", 2)[0]
	if !regexp.MustCompile(`^gig version \S+$`).MatchString(first) {
		t.Errorf("first line = %q, want `gig version <v>`", first)
	}
}

// The help-dump standard: hidden, valid JSON envelope naming the tool, and a
// tree that lists the visible commands but never help-dump itself.
func TestHelpDump_Envelope(t *testing.T) {
	o := opts{home: t.TempDir()}
	writeRoles(t, o.home, "fab", "roles: {triage: {}}\n")
	r := runEnv(t, o, "help-dump")
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	var doc struct {
		Tool          string `json:"tool"`
		SchemaVersion int    `json:"schema_version"`
		Root          struct {
			Name     string `json:"name"`
			Commands []struct {
				Name     string   `json:"name"`
				Aliases  []string `json:"aliases"`
				Usage    string   `json:"usage"`
				Commands []struct {
					Name string `json:"name"`
				} `json:"commands"`
			} `json:"commands"`
		} `json:"root"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &doc); err != nil {
		t.Fatalf("help-dump is not valid JSON: %v", err)
	}
	if doc.Tool != "gig" || doc.Root.Name != "gig" || doc.SchemaVersion != 1 {
		t.Errorf("envelope = %+v", doc)
	}
	names := map[string]bool{}
	aliases := map[string][]string{}
	children := map[string][]string{}
	for _, c := range doc.Root.Commands {
		names[c.Name] = true
		aliases[c.Name] = c.Aliases
		if c.Name == "who" && c.Usage != "gig who [role] [flags]" {
			t.Errorf("who usage = %q, want %q", c.Usage, "gig who [role] [flags]")
		}
		if c.Name == "run" && c.Usage != runUsage {
			t.Errorf("run usage = %q, want %q", c.Usage, runUsage)
		}
		for _, sub := range c.Commands {
			children[c.Name] = append(children[c.Name], sub.Name)
		}
	}
	for _, group := range []string{"context", "role"} {
		for _, want := range []string{"ls", "add", "rm"} {
			if !contains(children[group], want) {
				t.Errorf("%s lacks %q in the help-dump tree: %v", group, want, children[group])
			}
		}
	}
	for _, want := range []string{"skill", "update", "who", "clis", "preset", "start", "run", "context", "hooks", "role", "models", "doctor"} {
		if !names[want] {
			t.Errorf("tree missing %q: %v", want, names)
		}
	}
	if names["hook"] || names["events"] {
		t.Errorf("hidden aliases must not appear as top-level help-dump nodes: %v", names)
	}
	if len(aliases["context"]) != 1 || aliases["context"][0] != "hook" {
		t.Errorf("context aliases = %v, want [hook]", aliases["context"])
	}
	if len(aliases["hooks"]) != 1 || aliases["hooks"][0] != "events" {
		t.Errorf("hooks aliases = %v, want [events]", aliases["hooks"])
	}
	if names["help-dump"] || names["completion"] || names["help"] {
		t.Errorf("tree must not list plumbing commands: %v", names)
	}
	for _, role := range append(shippedRoleNames, "triage") {
		if names[role] {
			t.Errorf("role shorthand %q appeared in the command tree", role)
		}
	}
	if strings.Contains(run(t, "--help").stdout, "help-dump") {
		t.Error("help-dump must stay hidden from --help")
	}
}

func TestHelp_DescribesDoctorAndInstalledCLIs(t *testing.T) {
	o := opts{env: []string{"PATH=" + t.TempDir()}}
	for _, tc := range []struct {
		command []string
		text    []string
	}{
		{nil, []string{"gig doctor"}},
		{[]string{"doctor"}, []string{"read-only", "Examples:", "Exit codes", "0", "1", "2"}},
		{[]string{"clis"}, []string{"INSTALLED", "start", "PATH"}},
	} {
		r := runEnv(t, o, append(tc.command, "--help")...)
		if r.exit != 0 || r.stderr != "" {
			t.Errorf("help for %v: exit %d, stderr %q", tc.command, r.exit, r.stderr)
		}
		for _, phrase := range tc.text {
			if !strings.Contains(r.stdout, phrase) {
				t.Errorf("help for %v lacks %q", tc.command, phrase)
			}
		}
	}
}

func TestDocs_DescribeDoctorAndInstalledCLIs(t *testing.T) {
	for _, path := range []string{"README.md", "docs/site/skill.md"} {
		content := readFile(t, filepath.Join("..", "..", "..", path))
		for _, phrase := range []string{"gig doctor", "INSTALLED"} {
			if !strings.Contains(content, phrase) {
				t.Errorf("%s lacks %q", path, phrase)
			}
		}
	}
}

func TestSkillPage_DocumentsDoctorCheckExit(t *testing.T) {
	page := readFile(t, filepath.Join("..", "..", "..", "docs", "site", "skill.md"))
	if !strings.Contains(strings.Join(strings.Fields(page), " "), "exit 1 with the normal result envelope and empty stderr") {
		t.Error("skill page must describe the JSON and stderr contract when a doctor check fails")
	}
}

// The skill standard: `gig skill` prints the canonical docs/site/skill.md
// byte for byte, and the embedded copy has not drifted from it.
func TestSkill_MatchesCanonical(t *testing.T) {
	canonical, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "site", "skill.md"))
	if err != nil {
		t.Fatalf("reading canonical skill bundle: %v", err)
	}
	r := run(t, "skill")
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	if r.stdout != string(canonical) {
		t.Error("gig skill differs from docs/site/skill.md; run `just sync-skill`")
	}
}

// The skill standard bounds the bundle: at most 150 lines, because agents pull
// it into context at use time.
func TestSkill_StaysWithinTheLineBudget(t *testing.T) {
	const budget = 150
	out := run(t, "skill").stdout
	if n := strings.Count(out, "\n"); n > budget {
		t.Errorf("skill bundle is %d lines, the budget is %d", n, budget)
	}
}

// The update standard: the literal flag shll probes for is in the help, and a
// build not installed via shll or Homebrew reports that and exits 0.
func TestUpdate_Contract(t *testing.T) {
	help := run(t, "update", "--help").stdout
	for _, flag := range []string{"--skip-brew-update", "--no-brew-update"} {
		if !strings.Contains(help, flag) {
			t.Errorf("update --help lacks %s:\n%s", flag, help)
		}
	}
	r := run(t, "update", "--skip-brew-update")
	if r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	if !strings.Contains(r.stdout, "not installed via shll or Homebrew") {
		t.Errorf("stdout = %q", r.stdout)
	}
}

// The root help lists start and run and no longer calls starting agents
// unimplemented.
func TestRootHelp_ListsStartAndRun(t *testing.T) {
	r := run(t, "--help")
	if r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	for _, want := range []string{"start", "run"} {
		if !regexp.MustCompile(`(?m)^\s+` + want + `\s`).MatchString(r.stdout) {
			t.Errorf("root help does not list %q:\n%s", want, r.stdout)
		}
	}
	if strings.Contains(r.stdout, "starting agents") {
		t.Errorf("root help still says starting agents is not implemented:\n%s", r.stdout)
	}
}

// The skill page describes start and run and no longer says there is no start
// command; it stays within the 150-line budget.
func TestSkillPage_DescribesStartAndRun(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "site", "skill.md"))
	if err != nil {
		t.Fatal(err)
	}
	page := string(data)
	for _, want := range []string{"gig start", "gig run"} {
		if !strings.Contains(page, want) {
			t.Errorf("skill page does not describe %q", want)
		}
	}
	if strings.Contains(page, "until this page lists a start command") {
		t.Error("skill page still says there is no start command")
	}
	if n := strings.Count(page, "\n"); n > 150 {
		t.Errorf("skill page is %d lines, limit 150", n)
	}
}

// The root help mentions hook and role, and no longer calls context hooks
// unimplemented.
func TestRootHelp_ListsHookAndRole(t *testing.T) {
	r := run(t, "--help")
	if r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	for _, want := range []string{"context", "hooks", "role"} {
		if !regexp.MustCompile(`(?m)^\s+` + want + `\s`).MatchString(r.stdout) {
			t.Errorf("root help does not list %q:\n%s", want, r.stdout)
		}
	}
	flat := strings.Join(strings.Fields(r.stdout), " ")
	if strings.Contains(flat, "hooks and model discovery") {
		t.Errorf("root help still says context hooks are not implemented:\n%s", r.stdout)
	}
}

// The root help lists models and no longer says model discovery is missing.
func TestRootHelp_ListsModels(t *testing.T) {
	r := run(t, "--help")
	if r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	if !regexp.MustCompile(`(?m)^\s+models\s`).MatchString(r.stdout) {
		t.Errorf("root help does not list models:\n%s", r.stdout)
	}
	flat := strings.Join(strings.Fields(r.stdout), " ")
	if strings.Contains(flat, "model discovery is not implemented yet") {
		t.Errorf("root help still says model discovery is not implemented:\n%s", r.stdout)
	}
	if !strings.Contains(flat, "models") {
		t.Errorf("the root description does not mention models:\n%s", r.stdout)
	}
}

// The skill page describes hook and role and no longer says they do not exist.
func TestSkillPage_DescribesHookAndRole(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "site", "skill.md"))
	if err != nil {
		t.Fatal(err)
	}
	page := string(data)
	for _, want := range []string{"gig context", "gig hook", "gig hooks", "gig role", "roles.d", "context.d", "hooks.d", "300 ms"} {
		if !strings.Contains(page, want) {
			t.Errorf("skill page does not describe %q", want)
		}
	}
	if strings.Contains(page, "do not exist yet") {
		t.Error("skill page still says hooks and role registration do not exist yet")
	}
}

// The skill page describes gig models and the discover key, and no longer says
// the command does not exist.
func TestSkillPage_DescribesModels(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "site", "skill.md"))
	if err != nil {
		t.Fatal(err)
	}
	page := string(data)
	for _, want := range []string{"gig models", "--refresh", "discover", "24 h"} {
		if !strings.Contains(page, want) {
			t.Errorf("skill page does not describe %q", want)
		}
	}
	if strings.Contains(page, "does not exist yet") {
		t.Error("skill page still says gig models does not exist yet")
	}
}

// The README lists gig models and no longer says discovery is still to come.
func TestReadme_ListsModels(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	readme := string(data)
	if !strings.Contains(readme, "gig models") {
		t.Error("README does not list gig models")
	}
	for _, stale := range []string{"Still to come", "Model discovery is not"} {
		if strings.Contains(readme, stale) {
			t.Errorf("README still says %q", stale)
		}
	}
}

func TestRootHelp_DescribesRoster(t *testing.T) {
	r := run(t, "-h")
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	flat := strings.Join(strings.Fields(r.stdout), " ")
	for _, want := range []string{"on a terminal", "menu", "prints the roster", "gig who --all", "at least 60 columns"} {
		if !strings.Contains(flat, want) {
			t.Errorf("root help omits %q:\n%s", want, r.stdout)
		}
	}
}

func TestWhoHelp_DescribesRoster(t *testing.T) {
	r := run(t, "who", "-h")
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	flags := strings.Index(r.stdout, "\nFlags:\n")
	examples := strings.Index(r.stdout, "\nExamples:\n")
	if flags < 0 || examples <= flags || !strings.Contains(r.stdout[flags:examples], "--all") ||
		!strings.Contains(r.stdout[examples:], "gig who --all") {
		t.Errorf("who help should list --all under Flags and show it under Examples:\n%s", r.stdout)
	}
}

func TestSkillPage_DescribesRoster(t *testing.T) {
	page := readFile(t, filepath.Join("..", "..", "..", "docs", "site", "skill.md"))
	for _, want := range []string{"gig who --all", "terminal", "interactive menu"} {
		if !strings.Contains(page, want) {
			t.Errorf("skill page omits %q", want)
		}
	}
}

func TestReadme_ListsRoster(t *testing.T) {
	readme := readFile(t, filepath.Join("..", "..", "..", "README.md"))
	for _, command := range []string{"gig", "gig who --all"} {
		if !regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(command) + `(?:[ \t]+#|[ \t]*$)`).MatchString(readme) {
			t.Errorf("README does not list %q", command)
		}
	}
}

func TestLookupHelp_DescribesNearMissRoles(t *testing.T) {
	for _, command := range []string{"who", "start", "run"} {
		t.Run(command, func(t *testing.T) {
			r := run(t, command, "-h")
			if r.exit != 0 || r.stderr != "" {
				t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
			}
			for _, text := range []string{"did you mean", "exit 2", "worker", "warning"} {
				if !strings.Contains(r.stdout, text) {
					t.Errorf("help is missing %q:\n%s", text, r.stdout)
				}
			}
		})
	}
}

func TestSkillPage_DescribesNameSuggestions(t *testing.T) {
	page := readFile(t, filepath.Join("..", "..", "..", "docs", "site", "skill.md"))
	_, roles, _ := strings.Cut(page, "## Roles and how they resolve\n")
	roles, _, _ = strings.Cut(roles, "\n## ")
	if !strings.Contains(roles, "near miss") || !strings.Contains(roles, "suggestion") || !strings.Contains(roles, "`worker`") {
		t.Error("skill page must explain near-miss refusal and worker fallback in the roles section")
	}
	_, errors, _ := strings.Cut(page, "## Errors and exit codes\n")
	errors, _, _ = strings.Cut(errors, "\n## ")
	if !strings.Contains(errors, "near-miss role") || !strings.Contains(errors, "command or preset") {
		t.Error("skill page must cover near-miss role errors and suggestions for commands and presets")
	}
}

func TestReadme_DescribesNearMissRoles(t *testing.T) {
	readme := readFile(t, filepath.Join("..", "..", "..", "README.md"))
	_, roles, _ := strings.Cut(readme, "- **Shipped roles**")
	roles, _, _ = strings.Cut(roles, "\n- ")
	if !strings.Contains(roles, "near miss") || !strings.Contains(roles, "suggestion") || !strings.Contains(roles, "`worker`") {
		t.Error("README shipped-roles bullet must explain near-miss refusal and worker fallback")
	}
}

func TestRootHelp_DescribesRoleShorthand(t *testing.T) {
	r := run(t, "-h")
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	for _, want := range []string{"gig <role>", "gig start <role>", "known role"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("root help omits %q:\n%s", want, r.stdout)
		}
	}
	flags := strings.Index(r.stdout, "\nFlags:\n")
	examples := strings.Index(r.stdout, "\nExamples:\n")
	if flags < 0 || examples <= flags || !strings.Contains(r.stdout[examples:], "\n  gig review\n") {
		t.Errorf("root help should show gig review as an example after Flags:\n%s", r.stdout)
	}
}

func TestCommandHelp_DescribesShorthandAndReservedNames(t *testing.T) {
	for _, tc := range []struct{ args, want []string }{
		{[]string{"start", "-h"}, []string{"gig <role>", "shorthand"}},
		{[]string{"role", "-h"}, []string{"gig command names cannot be registered"}},
		{[]string{"role", "add", "-h"}, []string{"gig command names cannot be registered", "1 a shipped role name, a gig command name"}},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			r := run(t, tc.args...)
			if r.exit != 0 || r.stderr != "" {
				t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
			}
			flat := strings.Join(strings.Fields(r.stdout), " ")
			for _, want := range tc.want {
				if !strings.Contains(flat, want) {
					t.Errorf("help omits %q:\n%s", want, r.stdout)
				}
			}
		})
	}
}

func TestSkillPage_DescribesShorthandAndReservedNames(t *testing.T) {
	page := readFile(t, filepath.Join("..", "..", "..", "docs", "site", "skill.md"))
	flat := strings.Join(strings.Fields(page), " ")
	for _, want := range []string{"`gig <role>`", "`gig start <role>`", "Commands win", "gig command name", "unknown first word"} {
		if !strings.Contains(flat, want) {
			t.Errorf("skill page omits %q", want)
		}
	}
}

func TestReadme_DescribesShorthandAndReservedNames(t *testing.T) {
	readme := readFile(t, filepath.Join("..", "..", "..", "README.md"))
	if !regexp.MustCompile(`(?m)^gig review[ \t]+#`).MatchString(readme) {
		t.Error("README commands should show gig review")
	}
	_, launching, _ := strings.Cut(readme, "- **Launching:**")
	launching, _, _ = strings.Cut(launching, "\n- ")
	if !strings.Contains(launching, "`gig <role>`") {
		t.Error("README launching bullet should describe the shorthand")
	}
	_, roles, _ := strings.Cut(readme, "- **Shipped roles**")
	roles, _, _ = strings.Cut(roles, "\n- ")
	if !strings.Contains(strings.Join(strings.Fields(roles), " "), "gig command names cannot be registered") {
		t.Error("README roles bullet should describe the command-name refusal")
	}
}

func TestLookupHelp_DescribesShortFlags(t *testing.T) {
	shortFlag := regexp.MustCompile(`[ \t]-[pcme][ \t]`)
	for _, command := range []string{"who", "start", "run"} {
		t.Run(command, func(t *testing.T) {
			r := run(t, command, "-h")
			if r.exit != 0 || r.stderr != "" {
				t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
			}
			flags := strings.Index(r.stdout, "Flags:")
			examples := strings.Index(r.stdout, "Examples:")
			if flags < 0 || examples <= flags {
				t.Fatalf("expected examples after flags:\n%s", r.stdout)
			}
			for _, flag := range []string{"-p, --preset", "-c, --cli", "-m, --model", "-e, --effort"} {
				if !strings.Contains(r.stdout[flags:examples], flag) {
					t.Errorf("flags block omits %q", flag)
				}
			}
			if !shortFlag.MatchString(r.stdout[examples:]) {
				t.Errorf("examples omit a short flag:\n%s", r.stdout[examples:])
			}
		})
	}
}

const effortWarningCondition = "unlisted values only if the CLI lists effort levels"

func TestLookupHelp_DescribesEffortWarnings(t *testing.T) {
	f := newFake(t)
	f.agent("claude")
	for _, command := range []string{"who", "start", "run"} {
		t.Run(command, func(t *testing.T) {
			r := runEnv(t, f.opts(), command, "-h")
			if r.exit != 0 || r.stderr != "" {
				t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
			}
			long, flags, _ := strings.Cut(r.stdout, "\nFlags:")
			help := strings.Join(strings.Fields(long), " ")
			for _, want := range []string{"--effort passes through", effortWarningCondition} {
				if !strings.Contains(help, want) {
					t.Errorf("help omits %q", want)
				}
			}
			_, effortFlag, _ := strings.Cut(flags, "-e, --effort ")
			effortFlag, _, _ = strings.Cut(effortFlag, "\n")
			for _, want := range []string{"(not saved)", effortWarningCondition} {
				if !strings.Contains(effortFlag, want) {
					t.Errorf("--effort flag description %q omits %q", effortFlag, want)
				}
			}
		})
	}
}

func TestPresetWriteHelp_DescribesCachedModelEfforts(t *testing.T) {
	m := newModelsEnv(t)
	r := runEnv(t, m.opts(), "preset", "put", "-h")
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	help := strings.Join(strings.Fields(r.stdout), " ")
	if want := "cached model list (gig models) for the role's model"; !strings.Contains(help, want) {
		t.Errorf("preset put help omits %q", want)
	}
}

func TestDocs_DescribeEffortChecks(t *testing.T) {
	for _, path := range []string{"docs/site/skill.md", "README.md"} {
		t.Run(path, func(t *testing.T) {
			doc := readFile(t, filepath.Join("..", "..", "..", path))
			flat := strings.Join(strings.Fields(strings.ReplaceAll(doc, "`", "")), " ")
			for _, want := range []string{"--effort passes through", effortWarningCondition, "cached model list (gig models)"} {
				if !strings.Contains(flat, want) {
					t.Errorf("%s omits %q", path, want)
				}
			}
		})
	}
}

// A bare `gig models` is a summary; the pages say so and name the way to the
// full list.
func TestDocs_DescribeTheModelsSummary(t *testing.T) {
	for _, path := range []string{"docs/site/skill.md", "README.md"} {
		t.Run(path, func(t *testing.T) {
			doc := readFile(t, filepath.Join("..", "..", "..", path))
			flat := strings.Join(strings.Fields(strings.ReplaceAll(doc, "`", "")), " ")
			for _, want := range []string{"summary row per CLI", "gig models <cli>"} {
				if !strings.Contains(flat, want) {
					t.Errorf("%s omits %q", path, want)
				}
			}
		})
	}
}

func TestRunHelp_DescribesPromptArgument(t *testing.T) {
	r := run(t, "run", "-h")
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	for _, text := range []string{
		runUsage, "prompt argument", "begins with -", "stdin", "argument", "flag:<name>",
		"reading the prompt from stdin; end with Ctrl-D", `echo "summarise the diff" | gig run fast`,
	} {
		if !strings.Contains(r.stdout, text) {
			t.Errorf("run help omits %q", text)
		}
	}
	_, examples, _ := strings.Cut(r.stdout, "Examples:")
	if !strings.HasPrefix(strings.TrimSpace(examples), `gig run fast "summarise the diff"`+"\n") {
		t.Errorf("first example should show a prompt argument:\n%s", examples)
	}
}

func TestSkillPage_DescribesPromptArgumentAndShortFlags(t *testing.T) {
	page := readFile(t, filepath.Join("..", "..", "..", "docs", "site", "skill.md"))
	flat := strings.Join(strings.Fields(page), " ")
	for _, want := range []string{"gig who [role] [-p P] [-c C] [-m M] [-e E]", "gig run [role] [prompt]", "second argument", "stdin"} {
		if !strings.Contains(flat, want) {
			t.Errorf("skill page omits %q", want)
		}
	}
}

func TestReadme_DescribesPromptArgumentAndShortFlags(t *testing.T) {
	readme := readFile(t, filepath.Join("..", "..", "..", "README.md"))
	_, launching, _ := strings.Cut(readme, "- **Launching:**")
	launching, _, _ = strings.Cut(launching, "\n- ")
	for _, want := range []string{"`gig run [role] [prompt]`", "second argument", "stdin"} {
		if !strings.Contains(strings.Join(strings.Fields(launching), " "), want) {
			t.Errorf("README launching bullet omits %q", want)
		}
	}
	for _, want := range []string{"`-p`", "`-c`", "`-m`", "`-e`", `gig run fast "fix the typo"`, `echo "fix the typo" | gig run fast`} {
		if !strings.Contains(readme, want) {
			t.Errorf("README omits %q", want)
		}
	}
}

func TestRootHelp_DescribesCompletion(t *testing.T) {
	o := opts{home: t.TempDir(), env: []string{"XDG_STATE_HOME=" + t.TempDir(), "PATH=" + t.TempDir()}}
	r := runEnv(t, o, "-h")
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	help := strings.Join(strings.Fields(r.stdout), " ")
	for _, want := range []string{"gig completion <shell>", "commands, roles, presets, CLIs, models and efforts"} {
		if !strings.Contains(help, want) {
			t.Errorf("root help does not include %q:\n%s", want, r.stdout)
		}
	}

	dump := runEnv(t, o, "help-dump")
	if dump.exit != 0 || dump.stderr != "" {
		t.Fatalf("help-dump: exit %d, stderr %q", dump.exit, dump.stderr)
	}
	var doc struct {
		Root struct {
			Text string `json:"text"`
		} `json:"root"`
	}
	if err := json.Unmarshal([]byte(dump.stdout), &doc); err != nil {
		t.Fatalf("help-dump is not valid JSON: %v", err)
	}
	if !strings.Contains(doc.Root.Text, "gig completion <shell>") {
		t.Error("help-dump root text does not mention completion")
	}
}

func TestDocs_DescribeCompletion(t *testing.T) {
	repo := filepath.Join("..", "..", "..")
	for _, tc := range []struct {
		path string
		want []string
	}{
		{"docs/site/install.md", []string{
			"## Shell completion",
			"source <(gig completion zsh)",
			"source <(gig completion bash)",
			"gig completion fish > ~/.config/fish/completions/gig.fish",
		}},
		{"README.md", []string{"docs/site/install.md#shell-completion"}},
		{"docs/site/skill.md", []string{"gig completion <shell>"}},
	} {
		t.Run(tc.path, func(t *testing.T) {
			doc := readFile(t, filepath.Join(repo, tc.path))
			for _, want := range tc.want {
				if !strings.Contains(doc, want) {
					t.Errorf("missing %q", want)
				}
			}
		})
	}
}
