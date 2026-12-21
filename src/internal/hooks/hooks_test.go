package hooks

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sahil87/gig/internal/presets"
)

// sh is the argv of a hook that runs script under /bin/sh; extra become $0, $1, ….
func sh(script string, extra ...string) []string {
	return append([]string{"/bin/sh", "-c", script}, extra...)
}

// set builds a Set directly from name → argv, in name order as Load would.
func set(argvs map[string][]string) *Set {
	s := &Set{}
	for _, name := range sortedKeys(argvs) {
		s.Hooks = append(s.Hooks, Hook{Name: name, Argv: argvs[name]})
	}
	return s
}

func sortedKeys(m map[string][]string) []string {
	var keys []string
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func usableOnly(names ...string) func(string) bool {
	return func(p string) bool {
		for _, n := range names {
			if n == p {
				return true
			}
		}
		return false
	}
}

func writeHookFile(t *testing.T, root, name, body string) string {
	t.Helper()
	return writeFileIn(t, root, "context.d", name, body)
}

func writeLegacyHookFile(t *testing.T, root, name, body string) string {
	t.Helper()
	return writeFileIn(t, root, "hooks.d", name, body)
}

func writeFileIn(t *testing.T, root, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(root, dir, name+".yaml")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestParseAnswer_Builtin(t *testing.T) {
	for _, tc := range []struct{ name, output, preset, source, verdict string }{
		{"true", `{"builtin":true,"source":"two\nlines"}`, presets.Default, "two lines", ""},
		{"empty preset", `{"builtin":true,"preset":""}`, presets.Default, "", ""},
		{"false", `{"builtin":false}`, "", "", ""},
		{"false with preset", `{"builtin":false,"preset":"codex"}`, "codex", "", ""},
		{"string", `{"builtin":"yes"}`, "", "", "printed invalid output"},
		{"null with preset", `{"builtin":null,"preset":"codex"}`, "", "", "printed invalid output"},
		{"ambiguous", `{"builtin":true,"preset":"codex"}`, "", "", "answered both preset and builtin"},
		{"ambiguous invalid name", `{"builtin":true,"preset":"a/b"}`, "", "", "answered both preset and builtin"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var want *Answer
			if tc.preset != "" {
				want = &Answer{Hook: "h", Preset: tc.preset, Source: tc.source}
			}
			got, verdict := parseAnswer("h", []byte(tc.output), false)
			if !reflect.DeepEqual(got, want) || verdict != tc.verdict {
				t.Errorf("answer %+v, verdict %q, want %+v, %q", got, verdict, want, tc.verdict)
			}
		})
	}
}

// R11: the classification table, one row per outcome.
func TestRun_Classification(t *testing.T) {
	bigSource := `printf '{"preset":"codex","source":"'; head -c 70000 /dev/zero | tr '\0' a; printf '"}'`
	cases := []struct {
		name    string
		script  string
		win     string // winning preset, "" when none
		warning string // substring of the single warning, "" for none
	}{
		{"answers", `echo '{"preset":"codex"}'`, "codex", ""},
		{"empty stdout", `exit 0`, "", ""},
		{"whitespace stdout", `printf ' \n\n'`, "", ""},
		{"empty object", `echo '{}'`, "", ""},
		{"empty preset", `echo '{"preset":""}'`, "", ""},
		{"non-zero exit", `echo '{"preset":"codex"}'; exit 3`, "", `hook "h" exited with status 3; skipped`},
		{"not json", `echo 'not json'`, "", `hook "h" printed invalid output; skipped`},
		{"not an object", `echo '["codex"]'`, "", `hook "h" printed invalid output; skipped`},
		{"trailing data", `echo '{"preset":"codex"} {"preset":"codex"}'`, "", `hook "h" printed invalid output; skipped`},
		{"over 64 KiB", bigSource, "", `hook "h" printed invalid output; skipped`},
		{"preset not a string", `echo '{"preset":7}'`, "", `hook "h" answered an invalid preset name; skipped`},
		{"preset null", `echo '{"preset":null}'`, "", `hook "h" answered an invalid preset name; skipped`},
		{"preset fails the name rule", `echo '{"preset":"a/b"}'`, "", `hook "h" answered an invalid preset name; skipped`},
		{"preset undefined", `echo '{"preset":"nope"}'`, "", `hook "h" names preset "nope", which is not defined; skipped`},
		{"unknown keys ignored", `echo '{"preset":"codex","extra":[1]}'`, "codex", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out := set(map[string][]string{"h": sh(c.script)}).Run("worker", t.TempDir(), usableOnly("codex"))
			got := ""
			if out.Winner != nil {
				got = out.Winner.Preset
			}
			if got != c.win {
				t.Errorf("winner = %+v, want preset %q", out.Winner, c.win)
			}
			switch {
			case c.warning == "" && len(out.Warnings) != 0:
				t.Errorf("warnings = %v, want none", out.Warnings)
			case c.warning != "" && (len(out.Warnings) != 1 || !strings.Contains(out.Warnings[0], c.warning)):
				t.Errorf("warnings = %v, want one containing %q", out.Warnings, c.warning)
			}
		})
	}
}

func TestRun_CouldNotStart(t *testing.T) {
	out := set(map[string][]string{"h": {"/nonexistent/gig-hook"}}).Run("session", t.TempDir(), usableOnly("codex"))
	if out.Winner != nil || len(out.Warnings) != 1 || !strings.Contains(out.Warnings[0], `hook "h" could not start: `) || !strings.HasSuffix(out.Warnings[0], "; skipped") {
		t.Errorf("outcome = %+v", out)
	}
}

// R11: source is one line, at most 200 characters; a non-string is ignored.
func TestRun_SourceText(t *testing.T) {
	long := strings.Repeat("x", 300)
	cases := []struct{ script, want string }{
		{`echo '{"preset":"codex","source":"group g"}'`, "group g"},
		{`printf '%s' '{"preset":"codex","source":"a\nb\r\nc"}'`, "a b  c"}, // printf %s: no shell escapes
		{`echo '{"preset":"codex","source":"` + long + `"}'`, strings.Repeat("x", MaxSourceLen)},
		{`echo '{"preset":"codex","source":5}'`, ""},
	}
	for _, c := range cases {
		out := set(map[string][]string{"h": sh(c.script)}).Run("worker", t.TempDir(), usableOnly("codex"))
		if out.Winner == nil || out.Winner.Source != c.want || out.Winner.Hook != "h" {
			t.Errorf("%s: winner = %+v, want source %q", c.script, out.Winner, c.want)
		}
	}
}

// R8: hooks run one after another in the order of the Set; the first usable
// answer wins and the rest never start.
func TestRun_FirstUsableAnswerWins(t *testing.T) {
	dir := t.TempDir()
	mark := func(name string) string { return filepath.Join(dir, name) }
	hooks := map[string][]string{
		"a": sh(`: > "$0"; echo '{"preset":"codex","source":"from a"}'`, mark("a")),
		"b": sh(`: > "$0"; echo '{"preset":"claude"}'`, mark("b")),
	}
	out := set(hooks).Run("worker", t.TempDir(), usableOnly("codex", "claude"))
	if out.Winner == nil || out.Winner.Hook != "a" || out.Winner.Preset != "codex" || out.Winner.Source != "from a" {
		t.Fatalf("winner = %+v", out.Winner)
	}
	if _, err := os.Stat(mark("b")); err == nil {
		t.Error("hook b ran although a had already answered")
	}
}

// R11: an undefined preset is skipped with a warning and the next hook runs;
// the first such answer is kept for display.
func TestRun_UndefinedPresetTriesNextHook(t *testing.T) {
	out := set(map[string][]string{
		"a": sh(`echo '{"preset":"nope","source":"s"}'`),
		"b": sh(`echo '{"preset":"codex"}'`),
		"c": sh(`echo '{"preset":"other"}'`),
	}).Run("worker", t.TempDir(), usableOnly("codex"))
	if out.Winner == nil || out.Winner.Hook != "b" {
		t.Fatalf("winner = %+v", out.Winner)
	}
	if out.Undefined == nil || out.Undefined.Hook != "a" || out.Undefined.Preset != "nope" || out.Undefined.Source != "s" {
		t.Errorf("undefined = %+v", out.Undefined)
	}
	if len(out.Warnings) != 1 || !strings.Contains(out.Warnings[0], `hook "a" names preset "nope"`) {
		t.Errorf("warnings = %v", out.Warnings)
	}
}

func TestRun_RecordsEachAskedHook(t *testing.T) {
	mark := filepath.Join(t.TempDir(), "after-winner")
	s := set(map[string][]string{
		"a": sh(`exit 0`),
		"b": sh(`echo '{"preset":"nope","source":"old context"}'`),
		"c": {"/nonexistent/gig-hook"},
		"d": sh(`exit 7`),
		"e": sh(`echo bad-json`),
		"f": sh(`echo '{"preset":"a/b"}'`),
		"g": sh(`sleep 5`),
		"h": sh(`echo '{"preset":"codex","source":"new context"}'`),
		"i": sh(`: > "$0"`, mark),
	})
	out := s.Run("session", t.TempDir(), usableOnly("codex"))
	want := []struct {
		hook, kind, preset, source, reason string
	}{
		{hook: "a", kind: "silent"},
		{hook: "b", kind: "undefined", preset: "nope", source: "old context"},
		{hook: "c", kind: "failed", reason: "could not start:"},
		{hook: "d", kind: "failed", reason: "exited with status 7"},
		{hook: "e", kind: "failed", reason: "printed invalid output"},
		{hook: "f", kind: "failed", reason: "answered an invalid preset name"},
		{hook: "g", kind: "timed-out"},
		{hook: "h", kind: "named", preset: "codex", source: "new context"},
	}
	if len(out.Records) != len(want) {
		t.Fatalf("records = %+v, want %d records", out.Records, len(want))
	}
	for i, w := range want {
		r := out.Records[i]
		if r.Hook != w.hook || string(r.Kind) != w.kind || r.Preset != w.preset || r.Source != w.source ||
			(w.reason == "" && r.Reason != "") || !strings.HasPrefix(r.Reason, w.reason) {
			t.Errorf("record %d = %+v, want %+v", i, r, w)
		}
	}
	if _, err := os.Stat(mark); !os.IsNotExist(err) {
		t.Errorf("hook after the winner ran or could not be checked: %v", err)
	}
	if out.Winner == nil || *out.Winner != (Answer{"h", "codex", "new context"}) ||
		out.Undefined == nil || *out.Undefined != (Answer{"b", "nope", "old context"}) ||
		len(out.Warnings) != 6 {
		t.Errorf("winner, undefined or warnings changed: %+v", out)
	}
}

func TestRun_NoHooksNoOutcome(t *testing.T) {
	out := (&Set{}).Run("worker", t.TempDir(), usableOnly())
	if out.Winner != nil || out.Undefined != nil || len(out.Warnings) != 0 {
		t.Errorf("outcome = %+v", out)
	}
}

// R9: the hook runs from argv without a shell, with the caller's environment
// and the role and cwd as one JSON line on stdin.
func TestRun_InvocationContract(t *testing.T) {
	t.Setenv("GIG_HOOK_TEST_MARK", "m1")
	rec := t.TempDir()
	script := `cat > "$0/stdin"; printf '%s' "$GIG_HOOK_TEST_MARK" > "$0/env"; printf '%s' "$1" > "$0/arg"; echo '{"preset":"codex"}'`
	cwd := t.TempDir()
	out := set(map[string][]string{"h": sh(script, rec, "$HOME;ls *")}).Run("review", cwd, usableOnly("codex"))
	if out.Winner == nil {
		t.Fatalf("outcome = %+v", out)
	}
	read := func(f string) string {
		b, err := os.ReadFile(filepath.Join(rec, f))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if got, want := read("stdin"), `{"role":"review","cwd":"`+cwd+`"}`+"\n"; got != want {
		t.Errorf("stdin = %q, want %q", got, want)
	}
	if read("env") != "m1" {
		t.Errorf("hook did not receive the caller's environment: %q", read("env"))
	}
	if read("arg") != "$HOME;ls *" {
		t.Errorf("argument = %q, want it passed verbatim (no shell interpolation)", read("arg"))
	}
}

// R10: a hook that outlives Timeout is killed and skipped, and Run returns
// promptly.
func TestRun_Timeout(t *testing.T) {
	start := time.Now()
	out := set(map[string][]string{"slow": sh(`sleep 5`)}).Run("worker", t.TempDir(), usableOnly("codex"))
	if d := time.Since(start); d > 1500*time.Millisecond {
		t.Errorf("Run took %v for a %v limit", d, Timeout)
	}
	if out.Winner != nil || len(out.Warnings) != 1 || out.Warnings[0] != `hook "slow" took longer than 300ms; skipped` {
		t.Errorf("outcome = %+v", out)
	}
}

// R10: the whole process group dies, so a grandchild cannot outlive the hook.
func TestRun_TimeoutKillsTheProcessGroup(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	start := time.Now()
	set(map[string][]string{"slow": sh(`sleep 30 & echo $! > "$0"; wait`, pidFile)}).Run("worker", t.TempDir(), usableOnly())
	if d := time.Since(start); d > 1500*time.Millisecond {
		t.Errorf("Run took %v", d)
	}
	raw, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || pid <= 0 {
		t.Fatalf("pid file = %q", raw)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid, 0); err == syscall.ESRCH {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	syscall.Kill(pid, syscall.SIGKILL)
	t.Errorf("grandchild %d survived the timeout", pid)
}

// R10: a grandchild that left the process group and still holds stdout open
// cannot hold the lookup past the limit either.
func TestRun_GrandchildHoldingStdoutDoesNotBlock(t *testing.T) {
	if _, err := exec.LookPath("setsid"); err != nil {
		t.Skip("setsid not available")
	}
	start := time.Now()
	out := set(map[string][]string{"h": sh(`setsid sleep 5 & sleep 5`)}).Run("worker", t.TempDir(), usableOnly())
	if d := time.Since(start); d > 1500*time.Millisecond {
		t.Errorf("Run took %v; a grandchild held the pipe open", d)
	}
	if len(out.Warnings) != 1 || !strings.Contains(out.Warnings[0], "took longer than 300ms") {
		t.Errorf("warnings = %v", out.Warnings)
	}
}

// R7: hooks.d/<name>.yaml with argv; fail-open per file; name order.
func TestLoad_ReadsHooksInNameOrder(t *testing.T) {
	root := t.TempDir()
	writeHookFile(t, root, "b", "argv: [xk, gig-context]\n")
	writeHookFile(t, root, "B", "argv: [upper]\n")
	writeHookFile(t, root, "a", "argv: [\"/bin/echo\", \"hi there\"]\n")
	s := Load(root)
	if len(s.Warnings) != 0 {
		t.Fatalf("warnings = %v", s.Warnings)
	}
	var names []string
	for _, h := range s.Hooks {
		names = append(names, h.Name)
	}
	if !reflect.DeepEqual(names, []string{"B", "a", "b"}) { // byte-wise: upper case sorts first
		t.Errorf("order = %v", names)
	}
	if h := s.Hooks[1]; !reflect.DeepEqual(h.Argv, []string{"/bin/echo", "hi there"}) || h.Path != filepath.Join(root, "context.d", "a.yaml") {
		t.Errorf("hook a = %+v", h)
	}
}

func TestLoad_MissingDirIsEmpty(t *testing.T) {
	s := Load(t.TempDir())
	if len(s.Hooks) != 0 || len(s.Warnings) != 0 {
		t.Errorf("set = %+v", s)
	}
}

func TestLoad_FailOpen(t *testing.T) {
	root := t.TempDir()
	writeHookFile(t, root, "good", "argv: [x]\nnote: hello\n")
	writeHookFile(t, root, "empty", "argv: []\n")
	writeHookFile(t, root, "blank-first", "argv: [\"\", x]\n")
	writeHookFile(t, root, "junk", ": : :")
	writeHookFile(t, root, "noargv", "other: 1\n")
	writeHookFile(t, root, "not a name", "argv: [x]\n")
	writeHookFile(t, root, "numbers", "argv: [1, 2]\n")
	s := Load(root)
	if len(s.Hooks) != 1 || s.Hooks[0].Name != "good" {
		t.Fatalf("hooks = %+v, want only good", s.Hooks)
	}
	joined := strings.Join(s.Warnings, "\n")
	for _, want := range []string{"empty.yaml", "blank-first.yaml", "junk.yaml", "noargv.yaml", "not a name", "numbers.yaml", "note"} {
		if !strings.Contains(joined, want) {
			t.Errorf("no warning mentions %q:\n%s", want, joined)
		}
	}
}

func TestAddRemove(t *testing.T) {
	root := t.TempDir()
	h, err := Add(root, "hexokit", []string{"xk", "gig-context", "-v"})
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(root, "context.d", "hexokit.yaml"); h.Path != want || h.Name != "hexokit" {
		t.Errorf("hook = %+v, want path %s", h, want)
	}
	if got := Load(root).Hooks; len(got) != 1 || !reflect.DeepEqual(got[0].Argv, []string{"xk", "gig-context", "-v"}) {
		t.Errorf("loaded = %+v", got)
	}
	// Same name replaces.
	if _, err := Add(root, "hexokit", []string{"other"}); err != nil {
		t.Fatal(err)
	}
	if got := Load(root).Hooks; len(got) != 1 || !reflect.DeepEqual(got[0].Argv, []string{"other"}) {
		t.Errorf("replaced = %+v", got)
	}
	if err := Remove(root, "hexokit"); err != nil {
		t.Fatal(err)
	}
	if len(Load(root).Hooks) != 0 {
		t.Error("hook still listed after Remove")
	}
	if err := Remove(root, "hexokit"); err == nil || !strings.Contains(err.Error(), `hook "hexokit" does not exist`) {
		t.Errorf("second Remove: %v", err)
	}
}

func TestLoad_ContextDirAndLegacyFallback(t *testing.T) {
	root := t.TempDir()
	writeHookFile(t, root, "shared", "argv: [from-context]\n")
	writeHookFile(t, root, "z-ctx", "argv: [z]\n")
	writeLegacyHookFile(t, root, "shared", "argv: [from-legacy]\n")
	writeLegacyHookFile(t, root, "a-legacy", "argv: [a]\n")

	s := Load(root)
	if len(s.Warnings) != 0 {
		t.Fatalf("warnings = %v", s.Warnings)
	}
	want := []Hook{
		{Name: "a-legacy", Argv: []string{"a"}, Path: filepath.Join(root, "hooks.d", "a-legacy.yaml")},
		{Name: "shared", Argv: []string{"from-context"}, Path: filepath.Join(root, "context.d", "shared.yaml")},
		{Name: "z-ctx", Argv: []string{"z"}, Path: filepath.Join(root, "context.d", "z-ctx.yaml")},
	}
	if !reflect.DeepEqual(s.Hooks, want) {
		t.Errorf("hooks = %+v, want %+v", s.Hooks, want)
	}
}

func TestAdd_MigratesLegacyHook(t *testing.T) {
	root := t.TempDir()
	legacy := writeLegacyHookFile(t, root, "hexokit", "argv: [old]\n")

	h, err := Add(root, "hexokit", []string{"xk", "gig-context"})
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(root, "context.d", "hexokit.yaml"); h.Path != want {
		t.Errorf("path = %q, want %q", h.Path, want)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Errorf("legacy %s still exists after Add migration (err=%v)", legacy, err)
	}
	got := Load(root).Hooks
	if len(got) != 1 || !reflect.DeepEqual(got[0].Argv, []string{"xk", "gig-context"}) {
		t.Errorf("loaded = %+v", got)
	}
}

func TestRemove_BothDirectories(t *testing.T) {
	root := t.TempDir()
	legacyOnly := writeLegacyHookFile(t, root, "only-legacy", "argv: [a]\n")
	if err := Remove(root, "only-legacy"); err != nil {
		t.Fatalf("Remove legacy-only: %v", err)
	}
	if _, err := os.Stat(legacyOnly); !os.IsNotExist(err) {
		t.Errorf("legacy file still exists: %v", err)
	}

	ctxBoth := writeHookFile(t, root, "both", "argv: [new]\n")
	legacyBoth := writeLegacyHookFile(t, root, "both", "argv: [old]\n")
	if err := Remove(root, "both"); err != nil {
		t.Fatalf("Remove both: %v", err)
	}
	for _, p := range []string{ctxBoth, legacyBoth} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s still exists after Remove: %v", p, err)
		}
	}
	if err := Remove(root, "both"); err == nil || !strings.Contains(err.Error(), `hook "both" does not exist`) {
		t.Errorf("Remove absent from both: %v", err)
	}
}

func TestLoad_SeparatesContextAndLegacyDiagnostics(t *testing.T) {
	root := t.TempDir()
	writeHookFile(t, root, "bad-ctx", "argv: []\n")
	writeLegacyHookFile(t, root, "leg-ok", "argv: [echo]\n")
	writeLegacyHookFile(t, root, "bad-leg", "argv: []\n")

	s := Load(root)
	if !reflect.DeepEqual(s.LegacyNames, []string{"leg-ok"}) {
		t.Errorf("LegacyNames = %v, want [leg-ok]", s.LegacyNames)
	}
	if len(s.ContextWarnings) != 1 || !strings.Contains(s.ContextWarnings[0], "bad-ctx.yaml") {
		t.Errorf("ContextWarnings = %v", s.ContextWarnings)
	}
	if len(s.LegacyWarnings) != 1 || !strings.Contains(s.LegacyWarnings[0], "bad-leg.yaml") {
		t.Errorf("LegacyWarnings = %v", s.LegacyWarnings)
	}
	if len(s.Warnings) != 2 {
		t.Errorf("Warnings = %v, want 2 combined warnings", s.Warnings)
	}
}
