package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// fakeScript is the fake agent: a /bin/sh script that records what it was
// given into the directory named by GIG_FAKE_REC, prints known text and exits
// as told. argv is written NUL-delimited so empty and multi-line arguments
// survive; stdin is recorded byte for byte.
const fakeScript = `#!/bin/sh
# A version probe must be predictable for doctor: report an old version.
if [ "$1" = "--version" ]; then printf '%s 0.0.1 (fake)\n' "${0##*/}"; exit 0; fi
# An auth readiness probe is a read-only check for doctor/auth status, not an agent launch.
if [ "$1" = "auth" ] && [ "$2" = "status" ]; then exit 0; fi
rec="$GIG_FAKE_REC"
: > "$rec/argv"
for a in "$@"; do printf '%s\0' "$a" >> "$rec/argv"; done
pwd -P > "$rec/pwd"
echo $$ > "$rec/pid"
: > "$rec/env"
for n in $GIG_FAKE_ENVS; do eval "printf '%s=%s\n' $n \"\${$n}\"" >> "$rec/env"; done
cat > "$rec/stdin"
if [ -n "$GIG_FAKE_KILL" ]; then kill -$GIG_FAKE_KILL $$; fi
if [ -n "$GIG_FAKE_WAIT" ]; then
  trap 'echo TERM > "$rec/signal"; exit "${GIG_FAKE_TERM_EXIT:-0}"' TERM
  : > "$rec/ready"
  while :; do sleep 0.05; done
fi
printf '%s' "${GIG_FAKE_OUT-out}"
printf '%s' "${GIG_FAKE_ERR-err}" >&2
exit "${GIG_FAKE_EXIT:-0}"
`

// fakeEnv is a temp HOME, a bin/ directory of fake agents that comes first on
// PATH, and a record directory the fakes write into.
type fakeEnv struct {
	t         *testing.T
	home, bin string
	rec, dir  string // dir is the working directory every invocation shares
}

func newFake(t *testing.T) *fakeEnv {
	t.Helper()
	return &fakeEnv{t: t, home: t.TempDir(), bin: t.TempDir(), rec: t.TempDir(), dir: t.TempDir()}
}

// agent installs the fake as an executable called name in bin/.
func (f *fakeEnv) agent(name string) {
	f.t.Helper()
	path := filepath.Join(f.bin, name)
	if err := os.WriteFile(path, []byte(fakeScript), 0o755); err != nil {
		f.t.Fatal(err)
	}
}

// cli installs the fake as <name> and writes a user definition for it whose
// start is `<name> --start` and whose run is `<name> --run`, with the given
// prompt mode and any extra YAML lines appended.
func (f *fakeEnv) cli(name, prompt, extra string) {
	f.t.Helper()
	f.agent(name)
	body := "description: fake agent\nstart: [" + name + ", --start]\nrun: [" + name + ", --run]\n"
	if prompt != "" {
		body += "prompt: " + prompt + "\n"
	}
	writeCLI(f.t, f.home, name, body+extra)
}

// opts is the invocation environment: this HOME, the fakes first on PATH, and
// the record directory, plus extra KEY=VALUE entries.
func (f *fakeEnv) opts(env ...string) opts {
	return opts{home: f.home, dir: f.dir, path: f.bin, env: append([]string{"GIG_FAKE_REC=" + f.rec}, env...)}
}

func (f *fakeEnv) read(file string) string {
	f.t.Helper()
	data, err := os.ReadFile(filepath.Join(f.rec, file))
	if err != nil {
		f.t.Fatalf("the fake agent recorded no %s: %v", file, err)
	}
	return string(data)
}

// ran reports whether the fake agent started at all.
func (f *fakeEnv) ran() bool {
	_, err := os.Stat(filepath.Join(f.rec, "argv"))
	return err == nil
}

// argv is what the fake agent was started with.
func (f *fakeEnv) argv() []string {
	f.t.Helper()
	raw := f.read("argv")
	if raw == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(raw, "\x00"), "\x00")
}

func (f *fakeEnv) wantArgv(want ...string) {
	f.t.Helper()
	if got := f.argv(); !reflect.DeepEqual(got, want) {
		f.t.Errorf("agent argv =\n  %q\nwant\n  %q", got, want)
	}
}

func TestLaunch_UnlistedEffortWarnsBeforeAgentOutput(t *testing.T) {
	for _, command := range []string{"start", "run"} {
		t.Run(command, func(t *testing.T) {
			f := newFake(t)
			f.agent("claude")
			r := runEnv(t, f.opts("GIG_FAKE_ERR=agent stderr"), command, "review", "--effort", "ultra")
			want := "warning: " + ultraEffortWarning + "\nagent stderr"
			if r.exit != 0 || r.stderr != want {
				t.Errorf("exit = %d, stderr = %q, want exit 0 and stderr %q", r.exit, r.stderr, want)
			}
			argv := f.argv()
			if len(argv) < 2 || !reflect.DeepEqual(argv[len(argv)-2:], []string{"--effort", "ultra"}) {
				t.Errorf("agent argv = %q, want --effort ultra", argv)
			}
		})
	}
}

func (f *fakeEnv) wantNotRun() {
	f.t.Helper()
	if f.ran() {
		f.t.Errorf("the agent ran (argv %q), want it never started", f.argv())
	}
}

// openPipe returns a stdin that is open but never written to or closed: a gig
// that reads it before failing hangs until the test times out.
func openPipe(t *testing.T) *os.File {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close(); w.Close() })
	return r
}

// codexWorkerArgs is what `gig who worker --preset claude-codex-kimi` starts with.
var codexWorkerArgs = []string{
	"--dangerously-bypass-approvals-and-sandbox", "-m", "gpt-6.3-astra", "-c", "model_reasoning_effort=high",
}

// R2, R5: arguments after -- are appended verbatim, after the resolved argv;
// the agent runs in the caller's directory.
func TestStart_ExtraArgsAfterDash(t *testing.T) {
	f := newFake(t)
	f.agent("codex")
	dir := t.TempDir()
	o := f.opts()
	o.dir = dir
	r := runEnv(t, o, "start", "worker", "--preset", "claude-codex-kimi", "--", "--foo")
	if r.exit != 0 || r.stdout != "out" || r.stderr != "err" {
		t.Fatalf("exit %d, stdout %q, stderr %q", r.exit, r.stdout, r.stderr)
	}
	f.wantArgv(append(append([]string{}, codexWorkerArgs...), "--foo")...)
	want, _ := filepath.EvalSymlinks(dir)
	if got := strings.TrimSpace(f.read("pwd")); got != want {
		t.Errorf("agent ran in %q, want the caller's directory %q", got, want)
	}
}

// R2: no shell is involved, so spaces, quotes and metacharacters arrive as
// given; tokens after -- (even --json) are never read by gig; -- alone is fine.
func TestStart_ExtraArgsVerbatim(t *testing.T) {
	f := newFake(t)
	f.cli("fake", "", "")
	extra := []string{"a b", "$HOME", "*", `"q"`, "--json", "--cli", "x", ""}
	r := runEnv(t, f.opts(), append([]string{"start", "--cli", "fake", "--"}, extra...)...)
	if r.exit != 0 || r.stdout != "out" {
		t.Fatalf("exit %d, stdout %q, stderr %q", r.exit, r.stdout, r.stderr)
	}
	f.wantArgv(append([]string{"--start"}, extra...)...)

	r = runEnv(t, f.opts(), "start", "--cli", "fake", "--")
	if r.exit != 0 {
		t.Fatalf("`--` with nothing after it: exit %d, stderr %q", r.exit, r.stderr)
	}
	f.wantArgv("--start")
}

// R2: with no role, arguments after -- go to the session role's agent.
func TestStart_DefaultRoleWithExtraArgs(t *testing.T) {
	f := newFake(t)
	f.agent("claude")
	dir := filepath.Join(t.TempDir(), "proj")
	mkdir(t, dir)
	o := f.opts()
	o.dir = dir
	if r := runEnv(t, o, "start", "--", "--resume"); r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	f.wantArgv("--permission-mode", "bypassPermissions", "-n", "proj", "--model", "opus", "--effort", "high", "--resume")
}

// R5: the agent replaces gig: same PID, the agent's exit code is gig's, and
// stdin reaches it.
func TestStart_ReplacesProcess(t *testing.T) {
	f := newFake(t)
	f.agent("codex")
	o := f.opts("GIG_FAKE_EXIT=5")
	o.stdin = "typed input"
	p := startEnv(t, o, "start", "worker", "--preset", "claude-codex-kimi", "--", "--foo")
	pid := p.pid()
	r := p.wait()
	if r.exit != 5 {
		t.Errorf("exit = %d, want the agent's 5 (stderr %q)", r.exit, r.stderr)
	}
	if got := strings.TrimSpace(f.read("pid")); got != strconv.Itoa(pid) {
		t.Errorf("agent pid = %s, want gig's own %d (an exec, not a child)", got, pid)
	}
	if got := f.read("stdin"); got != "typed input" {
		t.Errorf("agent stdin = %q, want gig's", got)
	}
}

// R6: --cli, --model and --effort change the launched argv exactly as they
// change `gig who`'s command.start.
func TestStart_OverridesMatchWho(t *testing.T) {
	cases := [][]string{
		{"worker", "--cli", "codex", "--model", "m1", "--effort", "low"},
		{"review", "--preset", "claude-codex-kimi"},
		{"fast", "--model", "sonnet", "--effort", "low"},
		{"--effort", "max"},
		{"worker", "--cli", "claude", "--model", "haiku"},
	}
	for _, args := range cases {
		t.Run(strings.Join(args, "_"), func(t *testing.T) {
			f := newFake(t)
			f.agent("claude")
			f.agent("codex")
			f.agent("agy")
			f.agent("kimi")
			who, _ := whoJSON(t, f.opts(), args...)
			cmd := who.Result.Command.Start
			if r := runEnv(t, f.opts(), append([]string{"start"}, args...)...); r.exit != 0 {
				t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
			}
			f.wantArgv(cmd[1:]...)
		})
	}
}

func TestStartRun_ShortFlagsMatchLongFlags(t *testing.T) {
	for _, command := range []string{"start", "run"} {
		t.Run(command, func(t *testing.T) {
			f := newFake(t)
			f.agent("codex")
			o := f.opts()
			o.stdin = "do it\n"
			want := runEnv(t, o, command, "worker", "--preset", "claude-codex-kimi", "--cli", "codex", "--model", "gpt-5.6-sol", "--effort", "xhigh")
			if want != (result{stdout: "out", stderr: "err"}) {
				t.Fatalf("long flags = %+v, want the agent's output and exit 0", want)
			}
			argv := f.argv()
			if got := runEnv(t, o, command, "worker", "-p", "claude-codex-kimi", "-c", "codex", "-m", "gpt-5.6-sol", "-e", "xhigh"); got != want {
				t.Fatalf("short flags = %+v, long flags = %+v", got, want)
			}
			f.wantArgv(argv...)
		})
	}
}

func TestStartRun_EmptyAttachedShortValues(t *testing.T) {
	for _, tc := range []struct {
		name, command string
		args          []string
	}{
		{"start", "start", []string{"start", "worker", "-p=", "-c=", "-m=", "-e="}},
		{"run", "run", []string{"run", "worker", "-p=", "-c=", "-m=", "-e="}},
		{"shorthand", "start", []string{"-p=", "-c=", "worker", "-m=", "-e="}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(t)
			f.agent("claude")
			o := f.opts()
			o.stdin = "do it\n"
			want := runEnv(t, o, tc.command, "worker", "--preset=", "--cli=", "--model=", "--effort=", "--", "-m=", "-c=")
			if want != (result{stdout: "out", stderr: "err"}) {
				t.Fatalf("long flags = %+v, want the agent's output and exit 0", want)
			}
			argv := f.argv()
			if got := runEnv(t, o, append(tc.args, "--", "-m=", "-c=")...); got != want {
				t.Fatalf("short flags = %+v, long flags = %+v", got, want)
			}
			f.wantArgv(argv...)
		})
	}
}

// R7: the prompt arrives per the definition's prompt mode, after the extra
// arguments; stdout, stderr and the exit code are the agent's own.
func TestRun_PromptModes(t *testing.T) {
	cases := []struct {
		name, prompt   string
		wantArgv       []string
		wantChildStdin string
	}{
		{"fake-stdin", "stdin", []string{"--run", "--x"}, "do it\n"},
		{"fake-arg", "argument", []string{"--run", "--x", "do it"}, ""},
		{"fake-flag", "flag:-p", []string{"--run", "--x", "-p", "do it"}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFake(t)
			f.cli(c.name, c.prompt, "")
			o := f.opts("GIG_FAKE_EXIT=7")
			o.stdin = "do it\n"
			r := runEnv(t, o, "run", "fast", "--cli", c.name, "--", "--x")
			if r.exit != 7 {
				t.Errorf("exit = %d, want the agent's 7", r.exit)
			}
			if r.stdout != "out" {
				t.Errorf("stdout = %q, want only the agent's %q", r.stdout, "out")
			}
			if r.stderr != "err" {
				t.Errorf("stderr = %q, want only the agent's err", r.stderr)
			}
			f.wantArgv(c.wantArgv...)
			if got := f.read("stdin"); got != c.wantChildStdin {
				t.Errorf("agent stdin = %q, want %q", got, c.wantChildStdin)
			}
		})
	}
}

func TestRun_PromptArgument(t *testing.T) {
	for _, mode := range []string{"stdin", "argument", "flag:-p"} {
		t.Run(mode, func(t *testing.T) {
			for _, prompt := range []struct{ name, text string }{
				{"plain", "do it"}, {"trailing newlines", "a\nb\n\n"}, {"empty", ""},
			} {
				t.Run(prompt.name, func(t *testing.T) {
					f := newFake(t)
					f.cli("fake", mode, "")
					o := f.opts("GIG_FAKE_EXIT=7")
					o.stdinFile = openPipe(t)
					r := runEnv(t, o, "run", "fast", prompt.text, "--cli", "fake", "--", "--flag")
					if r != (result{stdout: "out", stderr: "err", exit: 7}) {
						t.Fatalf("gig run = %+v, want the agent's output and exit 7", r)
					}
					wantArgv := []string{"--run", "--flag"}
					var wantStdin string
					switch mode {
					case "stdin":
						wantStdin = prompt.text
					case "argument":
						wantArgv = append(wantArgv, prompt.text)
					case "flag:-p":
						wantArgv = append(wantArgv, "-p", prompt.text)
					}
					f.wantArgv(wantArgv...)
					if got := f.read("stdin"); got != wantStdin {
						t.Errorf("agent stdin = %q, want %q", got, wantStdin)
					}
				})
			}
		})
	}
}

func TestRun_PromptFeedEndsWithAgent(t *testing.T) {
	f := newFake(t)
	f.cli("fake", "stdin", "")
	// An asynchronous shell command gets /dev/null as stdin by default.
	// Duplicate the pipe onto fd 3 first so the helper can explicitly inherit it.
	script := `#!/bin/sh
exec 3<&0
sleep 3 <&3 3<&- >/dev/null 2>&1 &
printf out
printf err >&2
exit 7
`
	if err := os.WriteFile(filepath.Join(f.bin, "fake"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	got := runEnv(t, f.opts(), "run", "fast", strings.Repeat("x", 96_000), "--cli", "fake", "--json")
	if got != (result{stdout: "out", stderr: "err", exit: 7}) {
		t.Errorf("gig run = %+v, want the agent's output and exit 7", got)
	}
	if elapsed := time.Since(started); elapsed >= 2*time.Second {
		t.Errorf("gig run took %s, want it to return before the helper exits", elapsed)
	}
}

func TestRun_RedirectedStdin(t *testing.T) {
	for _, input := range []struct{ name, contents string }{{"file", "hi\n"}, {"null device", ""}} {
		t.Run(input.name, func(t *testing.T) {
			f := newFake(t)
			f.cli("fake", "argument", "")
			path := os.DevNull
			if input.name == "file" {
				path = writeFile(t, filepath.Join(t.TempDir(), "prompt"), input.contents)
			}
			stdin, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer stdin.Close()
			o := f.opts()
			o.stdinFile = stdin
			if r := runEnv(t, o, "run", "fast", "--cli", "fake"); r != (result{stdout: "out", stderr: "err"}) {
				t.Fatalf("gig run = %+v, want the agent's output and exit 0", r)
			}
			f.wantArgv("--run", strings.TrimSuffix(input.contents, "\n"))
			if got := f.read("stdin"); got != "" {
				t.Errorf("agent stdin = %q, want empty", got)
			}
		})
	}
}

func TestRun_PromptArgumentFailsBeforeDelivery(t *testing.T) {
	for _, tc := range []struct {
		name          string
		args          []string
		exit          int
		code, message string
	}{
		{"near miss", []string{"sesion", "x"}, 2, "usage", `unknown role "sesion"; did you mean "session"?`},
		{"no run", []string{"fast", "x", "--cli", "nohead"}, 1, "operational", `CLI "nohead" cannot run headless (its definition has no run command)`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(t)
			f.agent("claude")
			writeCLI(t, f.home, "nohead", "description: interactive only\nstart: [claude]\n")
			o := f.opts()
			o.stdinFile = openPipe(t)
			args := append([]string{"run"}, tc.args...)
			assertNameError(t, runEnv(t, o, args...), tc.exit, "", tc.message)
			assertNameError(t, runEnv(t, o, append(args, "--json")...), tc.exit, tc.code, tc.message)
			f.wantNotRun()
		})
	}
}

// R7: argument and flag modes strip trailing newlines like "$(cat)"; stdin
// mode passes the bytes untouched; an empty prompt is one empty argument.
func TestRun_PromptNewlines(t *testing.T) {
	cases := []struct {
		name, prompt, stdin string
		wantArgv            []string
	}{
		{"nl-arg", "argument", "a\nb\r\n\n", []string{"--run", "a\nb"}},
		{"nl-flag", "flag:-p", "a\nb\n\n\n", []string{"--run", "-p", "a\nb"}},
		{"nl-arg", "argument", "keep inner\n\nspace  \n", []string{"--run", "keep inner\n\nspace  "}},
		{"nl-arg", "argument", "", []string{"--run", ""}},
		{"nl-arg", "argument", "\n\n", []string{"--run", ""}},
		{"nl-flag", "flag:-p", "", []string{"--run", "-p", ""}},
		{"nl-stdin", "stdin", "x\n\n", []string{"--run"}},
	}
	for i, c := range cases {
		t.Run(strconv.Itoa(i)+"_"+c.name, func(t *testing.T) {
			f := newFake(t)
			f.cli(c.name, c.prompt, "")
			o := f.opts()
			o.stdin = c.stdin
			if r := runEnv(t, o, "run", "--cli", c.name); r.exit != 0 {
				t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
			}
			f.wantArgv(c.wantArgv...)
			if c.prompt == "stdin" {
				if got := f.read("stdin"); got != c.stdin {
					t.Errorf("agent stdin = %q, want %q untouched", got, c.stdin)
				}
			}
		})
	}
}

// R7: a shipped run form works end to end (codex reads the prompt on stdin).
func TestRun_ShippedCodex(t *testing.T) {
	f := newFake(t)
	f.agent("codex")
	o := f.opts()
	o.stdin = "review this\n"
	r := runEnv(t, o, "run", "worker", "--preset", "claude-codex-kimi", "--", "--foo")
	if r.exit != 0 || r.stdout != "out" {
		t.Fatalf("exit %d, stdout %q, stderr %q", r.exit, r.stdout, r.stderr)
	}
	f.wantArgv(append(append([]string{"exec"}, codexWorkerArgs...), "--foo")...)
	if got := f.read("stdin"); got != "review this\n" {
		t.Errorf("agent stdin = %q", got)
	}
}

// R7: a signal-killed agent makes gig exit 128 plus the signal number.
func TestRun_SignalKilledAgent(t *testing.T) {
	f := newFake(t)
	f.cli("fake", "", "")
	r := runEnv(t, f.opts("GIG_FAKE_KILL=TERM"), "run", "--cli", "fake")
	if want := 128 + int(syscall.SIGTERM); r.exit != want {
		t.Errorf("exit = %d, want %d", r.exit, want)
	}
	if strings.Contains(r.stderr, "gig:") {
		t.Errorf("stderr = %q, want no gig: line for an agent failure", r.stderr)
	}
}

// R10: SIGTERM sent to gig while run waits reaches the agent, and gig exits
// with the agent's code rather than dying of the signal.
func TestRun_ForwardsSignals(t *testing.T) {
	f := newFake(t)
	f.cli("fake", "", "")
	o := f.opts("GIG_FAKE_WAIT=1", "GIG_FAKE_TERM_EXIT=3")
	o.stdin = "go\n"
	p := startEnv(t, o, "run", "--cli", "fake")
	ready := filepath.Join(f.rec, "ready")
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		if time.Now().After(deadline) {
			p.cmd.Process.Kill()
			t.Fatalf("the agent never started: %+v", p.wait())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := p.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	r := p.wait()
	if r.exit != 3 {
		t.Errorf("exit = %d, want the agent's 3 (stderr %q)", r.exit, r.stderr)
	}
	if got := strings.TrimSpace(f.read("signal")); got != "TERM" {
		t.Errorf("the agent recorded signal %q, want TERM", got)
	}
}

// R8: a definition without a run command cannot run; gig says so, naming the
// CLI, before it reads stdin. start still works for it.
func TestRun_NoRunCommand(t *testing.T) {
	f := newFake(t)
	f.agent("nohead")
	writeCLI(t, f.home, "nohead", "description: interactive only\nstart: [nohead, --start]\n")
	o := f.opts()
	o.stdinFile = openPipe(t)
	r := runEnv(t, o, "run", "--cli", "nohead")
	if r.exit != 1 || r.stdout != "" {
		t.Fatalf("exit %d, stdout %q, stderr %q", r.exit, r.stdout, r.stderr)
	}
	want := `gig: CLI "nohead" cannot run headless (its definition has no run command)`
	if !strings.Contains(r.stderr, want) {
		t.Errorf("stderr = %q, want it to contain %q", r.stderr, want)
	}
	f.wantNotRun()

	if r := runEnv(t, f.opts(), "start", "--cli", "nohead"); r.exit != 0 {
		t.Errorf("start on the same CLI: exit %d, stderr %q", r.exit, r.stderr)
	}
}

// R8: a binary that is not on PATH is exit 1 naming the CLI, the binary and
// the user definition to edit; run says so before it reads stdin.
func TestStartRun_BinaryNotOnPath(t *testing.T) {
	f := newFake(t)
	writeCLI(t, f.home, "ghost", "description: not installed\nstart: [gig-test-no-such-bin, --s]\nrun: [gig-test-no-such-bin, --r]\n")
	want := `gig: CLI "ghost" runs "gig-test-no-such-bin", which is not on PATH; install it, or point ~/.config/gig/clis/ghost.yaml at it`
	for _, cmd := range []string{"start", "run"} {
		t.Run(cmd, func(t *testing.T) {
			o := f.opts()
			o.stdinFile = openPipe(t)
			r := runEnv(t, o, cmd, "--cli", "ghost")
			if r.exit != 1 || r.stdout != "" {
				t.Fatalf("exit %d, stdout %q, stderr %q", r.exit, r.stdout, r.stderr)
			}
			if !strings.Contains(r.stderr, want) {
				t.Errorf("stderr = %q, want it to contain %q", r.stderr, want)
			}
		})
	}
}

const envDefinition = "env: { AGENT_KEY: \"$SOURCE_KEY\" }\n"

// R9: env references come from the caller's environment and override a
// variable of the same name; the agent sees nothing else added.
func TestStartRun_EnvReference(t *testing.T) {
	for _, cmd := range []string{"start", "run"} {
		t.Run(cmd, func(t *testing.T) {
			f := newFake(t)
			f.cli("fake-env", "", envDefinition)
			o := f.opts("SOURCE_KEY=s3cret", "AGENT_KEY=old", "GIG_FAKE_ENVS=AGENT_KEY SOURCE_KEY")
			if r := runEnv(t, o, cmd, "--cli", "fake-env"); r.exit != 0 {
				t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
			}
			if got, want := f.read("env"), "AGENT_KEY=s3cret\nSOURCE_KEY=s3cret\n"; got != want {
				t.Errorf("agent env = %q, want %q", got, want)
			}
		})
	}
}

func TestStartRun_EnvToggleLiteral(t *testing.T) {
	for _, cmd := range []string{"start", "run"} {
		t.Run(cmd, func(t *testing.T) {
			f := newFake(t)
			f.cli("fake-toggle", "", "env: { FLAG_ONE: \"1\", FLAG_ZERO: \"0\", FLAG_TRUE: \"true\", FLAG_FALSE: \"false\" }\n")
			o := f.opts("FLAG_ONE=0", "GIG_FAKE_ENVS=FLAG_ONE FLAG_ZERO FLAG_TRUE FLAG_FALSE")
			if r := runEnv(t, o, cmd, "--cli", "fake-toggle"); r.exit != 0 {
				t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
			}
			want := "FLAG_ONE=1\nFLAG_ZERO=0\nFLAG_TRUE=true\nFLAG_FALSE=false\n"
			if got := f.read("env"); got != want {
				t.Errorf("agent env = %q, want %q", got, want)
			}
		})
	}
}

// R9: an unset or empty reference fails before launch, naming both variables
// and never a value.
func TestStartRun_EnvReferenceMissing(t *testing.T) {
	cases := map[string][]string{
		"unset": {"AGENT_KEY=stale-value"},
		"empty": {"SOURCE_KEY=", "AGENT_KEY=stale-value"},
	}
	for name, env := range cases {
		for _, cmd := range []string{"start", "run"} {
			t.Run(name+"_"+cmd, func(t *testing.T) {
				f := newFake(t)
				f.cli("fake-env", "", envDefinition)
				o := f.opts(env...)
				o.stdinFile = openPipe(t)
				r := runEnv(t, o, cmd, "--cli", "fake-env")
				if r.exit != 1 || r.stdout != "" {
					t.Fatalf("exit %d, stdout %q, stderr %q", r.exit, r.stdout, r.stderr)
				}
				want := `gig: CLI "fake-env" needs $SOURCE_KEY (for AGENT_KEY), which is not set`
				if !strings.Contains(r.stderr, want) {
					t.Errorf("stderr = %q, want it to contain %q", r.stderr, want)
				}
				if strings.Contains(r.stderr, "stale-value") {
					t.Errorf("stderr prints an env value: %q", r.stderr)
				}
				f.wantNotRun()
			})
		}
	}
}

// R9: with several missing references the first in sorted NAME order is
// reported, and a value that is set is never printed.
func TestStart_EnvReferenceMissingSortedFirst(t *testing.T) {
	f := newFake(t)
	f.cli("multi", "", "env: { Z_KEY: \"$Z_SRC\", A_KEY: \"$A_SRC\", M_KEY: \"$M_SRC\" }\n")
	r := runEnv(t, f.opts("M_SRC=s3cret"), "start", "--cli", "multi")
	want := `gig: CLI "multi" needs $A_SRC (for A_KEY), which is not set`
	if r.exit != 1 || !strings.Contains(r.stderr, want) {
		t.Errorf("exit %d, stderr %q, want it to contain %q", r.exit, r.stderr, want)
	}
	if strings.Contains(r.stderr+r.stdout, "s3cret") {
		t.Error("an env value was printed")
	}
	f.wantNotRun()
}

// R3: nothing from gig reaches stdout on a launch path; warnings go to stderr.
func TestStartRun_StdoutIsOnlyTheAgents(t *testing.T) {
	for _, cmd := range []string{"start", "run"} {
		t.Run(cmd, func(t *testing.T) {
			f := newFake(t)
			f.cli("fake", "", "")
			// scribe is not a registered role; --effort is ignored by a CLI
			// whose argv takes none. Both warn.
			r := runEnv(t, f.opts(), cmd, "scribe", "--cli", "fake", "--effort", "high")
			if r.exit != 0 || r.stdout != "out" {
				t.Fatalf("exit %d, stdout %q, stderr %q", r.exit, r.stdout, r.stderr)
			}
			for _, w := range []string{
				`warning: role "scribe" is not registered; resolving it as a worker`,
				`warning: CLI "fake" takes no effort; --effort ignored`,
			} {
				if !strings.Contains(r.stderr, w) {
					t.Errorf("stderr = %q, want it to contain %q", r.stderr, w)
				}
			}
		})
	}
}

// R4: --json before -- puts gig's own pre-launch failures in the error
// envelope on stdout (and the message on stderr); a launched agent's output
// and failure are left alone.
func TestStartRun_JSONFailures(t *testing.T) {
	f := newFake(t)
	f.cli("fake", "", "")
	writeCLI(t, f.home, "nohead", "description: x\nstart: [fake]\n")
	writeCLI(t, f.home, "ghost", "description: x\nstart: [gig-test-no-such-bin]\nrun: [gig-test-no-such-bin]\n")
	writeCLI(t, f.home, "needs", "description: x\nstart: [fake]\nrun: [fake]\nenv: { K: \"$GIG_TEST_UNSET\" }\n")
	cases := []struct {
		name string
		args []string
		code string
		exit int
	}{
		{"start unknown cli", []string{"start", "--cli", "nope", "--json"}, "operational", 1},
		{"run unknown cli", []string{"run", "--cli", "nope", "--json"}, "operational", 1},
		{"unknown preset", []string{"run", "--preset", "nope", "--json"}, "operational", 1},
		{"no headless form", []string{"run", "--cli", "nohead", "--json"}, "operational", 1},
		{"binary missing", []string{"start", "--cli", "ghost", "--json"}, "operational", 1},
		{"env unset", []string{"run", "--cli", "needs", "--json"}, "operational", 1},
		{"usage start", []string{"start", "a", "b", "--json"}, "usage", 2},
		{"usage run", []string{"run", "--bogus", "--json"}, "usage", 2},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			o := f.opts()
			o.stdinFile = openPipe(t)
			r := runEnv(t, o, c.args...)
			if r.exit != c.exit {
				t.Fatalf("exit = %d, want %d (stderr %q)", r.exit, c.exit, r.stderr)
			}
			code, msg := errorEnvelope(t, r)
			if code != c.code || msg == "" {
				t.Errorf("stdout = %q, want a schema-1 %s error envelope", r.stdout, c.code)
			}
			if !strings.HasPrefix(r.stderr, "gig: "+msg) {
				t.Errorf("stderr = %q, want gig: %s", r.stderr, msg)
			}
		})
	}
}

// R4: with --json a launched agent's stdout is the only stdout, and its
// failure produces no envelope and no gig: line.
func TestStartRun_JSONLeavesTheAgentAlone(t *testing.T) {
	f := newFake(t)
	f.cli("fake", "", "")
	for _, cmd := range []string{"start", "run"} {
		t.Run(cmd, func(t *testing.T) {
			r := runEnv(t, f.opts("GIG_FAKE_EXIT=4"), cmd, "fast", "--cli", "fake", "--json")
			if r.exit != 4 || r.stdout != "out" || strings.Contains(r.stderr, "gig:") {
				t.Errorf("exit %d, stdout %q, stderr %q; want the agent's 4, out, no gig: line", r.exit, r.stdout, r.stderr)
			}
		})
	}
}

// R4, R2: --json after -- belongs to the agent; gig does not read it, so a
// gig failure there prints no envelope.
func TestStartRun_JSONAfterDashIsTheAgents(t *testing.T) {
	f := newFake(t)
	f.cli("fake", "", "")
	r := runEnv(t, f.opts(), "run", "--cli", "fake", "--", "--json")
	if r.exit != 0 || r.stdout != "out" {
		t.Fatalf("exit %d, stdout %q, stderr %q", r.exit, r.stdout, r.stderr)
	}
	f.wantArgv("--run", "--json")

	r = runEnv(t, f.opts(), "run", "--cli", "nope", "--", "--json")
	if r.exit != 1 || r.stdout != "" || !strings.HasPrefix(r.stderr, "gig: ") {
		t.Errorf("exit %d, stdout %q, stderr %q; want exit 1, empty stdout, a gig: line", r.exit, r.stdout, r.stderr)
	}
}

// R4: no $HOME is a gig failure before launch, as for who.
func TestStartRun_NoHome(t *testing.T) {
	for _, cmd := range []string{"start", "run"} {
		t.Run(cmd, func(t *testing.T) {
			r := runEnv(t, opts{noHome: true}, cmd, "--json")
			if r.exit != 1 {
				t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
			}
			if code, _ := errorEnvelope(t, r); code != "operational" {
				t.Errorf("stdout = %q", r.stdout)
			}
		})
	}
}

// Before --, start accepts a role and run accepts a role and a prompt.
// Extra positionals, invalid roles and unknown flags are usage errors.
func TestStartRun_UsageErrors(t *testing.T) {
	common := [][]string{
		{"bad role"},
		{"-bad"},
		{"--bogus"},
		{"worker", "--bogus", "--", "x"},
	}
	for _, cmd := range []string{"start", "run"} {
		tooMany := []string{"fast", "a"}
		if cmd == "run" {
			tooMany = append(tooMany, "b")
		}
		cases := append([][]string{tooMany, append(append([]string{}, tooMany...), "--", "c")}, common...)
		for _, args := range cases {
			t.Run(cmd+"_"+strings.Join(args, "_"), func(t *testing.T) {
				f := newFake(t)
				f.agent("claude")
				o := f.opts()
				o.stdinFile = openPipe(t)
				r := runEnv(t, o, append([]string{cmd}, args...)...)
				if r.exit != 2 || r.stdout != "" || !strings.HasPrefix(r.stderr, "gig: ") {
					t.Errorf("exit %d, stdout %q, stderr %q; want exit 2, empty stdout, a gig: line", r.exit, r.stdout, r.stderr)
				}
				f.wantNotRun()
			})
		}
	}
}

func TestStartRun_PositionalLimits(t *testing.T) {
	f := newFake(t)
	f.agent("claude")
	o := f.opts()
	o.stdinFile = openPipe(t)
	assertNameError(t, runEnv(t, o, "run", "fast", "a", "b"), 2, "",
		"accepts at most 2 arg(s) before --, received 3")
	for _, args := range [][]string{{"start", "fast", "a"}, {"fast", "a"}} {
		assertNameError(t, runEnv(t, o, args...), 2, "", "accepts at most 1 arg(s) before --, received 2")
	}
	assertNameError(t, runEnv(t, o, "run", "do it"), 2, "", `invalid role name "do it" (`+nameRule+")")
	f.wantNotRun()
}

// R1: start and run resolve exactly as who does for the same role and flags,
// including the same warnings, and a role plus extra args after -- is fine.
func TestStartRun_ResolveLikeWho(t *testing.T) {
	f := newFake(t)
	f.agent("codex")
	f.agent("claude")
	writePreset(t, f.home, "mine", "roles:\n  review: { cli: codex, model: pinned }\n")
	who, wr := whoJSON(t, f.opts(), "review", "--preset", "mine")
	if r := runEnv(t, f.opts(), "start", "review", "--preset", "mine", "--", "--z"); r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	f.wantArgv(append(append([]string{}, who.Result.Command.Start[1:]...), "--z")...)
	if wr.stderr != "" {
		t.Errorf("who warned: %q", wr.stderr)
	}
}
