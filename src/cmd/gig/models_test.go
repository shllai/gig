package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

// modelsEnv is a temp HOME, a temp XDG_STATE_HOME, and a tools/ directory of
// fake discovery scripts that comes first on PATH. A script counts its runs in
// <tools>/<name>.count, so a test can tell whether discovery ran.
type modelsEnv struct {
	t                  *testing.T
	home, state, tools string
}

func newModelsEnv(t *testing.T) *modelsEnv {
	t.Helper()
	m := &modelsEnv{t: t, home: t.TempDir(), state: t.TempDir(), tools: t.TempDir()}
	m.fakeCodex()
	m.fakeAgy()
	m.fakeCopilot()
	m.fakeOpenCode()
	m.fakePi(piTable)
	return m
}

func (m *modelsEnv) fakeACP(name, sessionResultJSON string) {
	m.t.Helper()
	m.script(name, `
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1,"agentInfo":{"name":"`+name+`","version":"1.0"}}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":%s}\n' "$id" '`+sessionResultJSON+`'
      ;;
  esac
done
`)
}

func (m *modelsEnv) fakeCopilot() {
	m.t.Helper()
	m.fakeACP("copilot", `{"sessionId":"cp_1","configOptions":[{"id":"model","category":"model","currentValue":"claude-sonnet-5","options":[{"value":"claude-sonnet-5","name":"Claude Sonnet 5","_meta":{"contextWindow":200000}},{"value":"gpt-5.4","name":"GPT 5.4"}]}]}`)
}

func (m *modelsEnv) fakeOpenCode() {
	m.t.Helper()
	m.fakeACP("opencode", `{"sessionId":"oc_1","configOptions":[{"id":"model","category":"model","currentValue":"openrouter/anthropic/claude-sonnet-5","options":[{"value":"openrouter/anthropic/claude-sonnet-5","name":"Claude Sonnet 5"},{"value":"openai/gpt-5.4","name":"GPT 5.4"}]},{"id":"effort","category":"thought_level","options":[{"value":"low","name":"Low"},{"value":"high","name":"High"}]}]}`)
}

// opts runs gig with this HOME and state dir and the fake tools on PATH.
func (m *modelsEnv) opts(env ...string) opts {
	return opts{home: m.home, path: m.tools, env: append([]string{"XDG_STATE_HOME=" + m.state}, env...)}
}

// fakeCodex puts a `codex` on PATH that lists one model, so a bare `gig models`
// never runs a real codex.
func (m *modelsEnv) fakeCodex() {
	m.t.Helper()
	m.script("codex", `cat <<'EOF'
{"models":[{"slug":"fake-codex","display_name":"Fake Codex","visibility":"list","supported_reasoning_levels":[{"effort":"low"},{"effort":"high"}]}]}
EOF
`)
}

// fakeAgyModels is `agy models` stdout: two families (carbon with three
// effort variants, 3.8 flash with two) and one standalone model, which fold into
// three rows. With the definition's own role models they are still three.
const fakeAgyModels = "gemini-4-carbon-medium\tGemini 4 Carbon (Medium)\n" +
	"gemini-4-carbon-high\tGemini 4 Carbon (High)\n" +
	"gemini-4-carbon-low\tGemini 4 Carbon (Low)\n" +
	"gemini-3.8-flash-high\tGemini 3.8 Flash (High)\n" +
	"gemini-3.8-flash-low\tGemini 3.8 Flash (Low)\n" +
	"gemini-pro-orchestrator\tOrchestrator\n"

// fakeAgy puts an `agy` on PATH that lists fakeAgyModels, so a bare
// `gig models` never runs a real agy. Like the real one, it prints its banner
// on stderr.
func (m *modelsEnv) fakeAgy() {
	m.t.Helper()
	m.script("agy", "echo 'Fetching available models...' >&2\ncat <<'EOF'\n"+fakeAgyModels+"EOF\n")
}

// script writes an executable /bin/sh script that appends to its run counter
// and then runs body, and returns its path.
func (m *modelsEnv) script(name, body string) string {
	m.t.Helper()
	text := "#!/bin/sh\necho run >> " + m.counter(name) + "\n" + body
	path := filepath.Join(m.tools, name)
	if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
		m.t.Fatal(err)
	}
	return path
}

func (m *modelsEnv) counter(name string) string { return filepath.Join(m.tools, name+".count") }

// runs is how many times the script called name has run.
func (m *modelsEnv) runs(name string) int {
	data, err := os.ReadFile(m.counter(name))
	if err != nil {
		return 0
	}
	return strings.Count(string(data), "run\n")
}

// goodJSON is what a well-behaved discovery script prints.
const goodJSON = `[{"id":"m1","label":"Model One","efforts":["low","high"],"default":true},{"id":"m2"}]`

// good installs a script called name that prints goodJSON.
func (m *modelsEnv) good(name string) string {
	return m.script(name, "cat <<'EOF'\n"+goodJSON+"\nEOF\n")
}

// cli writes a user CLI called name whose discovery is the script at path. Its
// definition names one model (def-model) and efforts low, medium and high.
func (m *modelsEnv) cli(name, scriptPath string) {
	m.t.Helper()
	writeCLI(m.t, m.home, name, fmt.Sprintf(`description: fake CLI %s
start: [%s, --effort, "{effort}"]
roles:
  worker: { model: def-model }
can: { effort: [low, medium, high] }
discover: { argv: [%q] }
`, name, name, scriptPath))
}

// cacheFile is where gig keeps name's cache entry under the temp state dir.
func (m *modelsEnv) cacheFile(name string) string {
	return filepath.Join(m.state, "gig", "models", name+".json")
}

// writeEntry hand-writes a cache entry for name, fetched age ago, for the
// discovery at scriptPath, holding one model called cached-model.
func (m *modelsEnv) writeEntry(name, scriptPath string, age time.Duration) {
	m.t.Helper()
	m.writeEntryFor(name, fmt.Sprintf(`{"argv":[%q]}`, scriptPath), age)
}

func (m *modelsEnv) writeEntryFor(name, specJSON string, age time.Duration, rows ...modelRow) {
	m.t.Helper()
	if len(rows) == 0 {
		rows = []modelRow{{ID: "cached-model", Label: "Cached", Efforts: []string{"high"}, Source: "tool"}}
	}
	models, err := json.Marshal(rows)
	if err != nil {
		m.t.Fatal(err)
	}
	fetched := time.Now().UTC().Add(-age).Format(time.RFC3339)
	writeFile(m.t, m.cacheFile(name), fmt.Sprintf(
		`{"schema":1,"cli":%q,"fetched_at":%q,"discover":%s,"default":"","models":%s}`,
		name, fetched, specJSON, models))
}

type modelRow struct {
	ID      string   `json:"id"`
	Label   string   `json:"label"`
	Efforts []string `json:"efforts"`
	Default bool     `json:"default"`
	Source  string   `json:"source"`
}

type modelsAnswer struct {
	CLI       string     `json:"cli"`
	Discovery string     `json:"discovery"`
	From      string     `json:"from"`
	FetchedAt string     `json:"fetched_at"`
	Models    []modelRow `json:"models"`
}

type modelsEnvelope struct {
	Schema   int                             `json:"schema"`
	Result   []modelsAnswer                  `json:"result"`
	Sources  json.RawMessage                 `json:"sources"`
	Warnings []string                        `json:"warnings"`
	Error    *struct{ Code, Message string } `json:"error"`
}

// modelsJSON runs `gig models --json <args>` and parses the envelope. It does
// not judge the exit code.
func modelsJSON(t *testing.T, o opts, args ...string) (modelsEnvelope, result) {
	t.Helper()
	r := runEnv(t, o, append([]string{"models"}, append(args, "--json")...)...)
	var env modelsEnvelope
	if err := json.Unmarshal([]byte(r.stdout), &env); err != nil {
		t.Fatalf("gig models %v: stdout is not JSON: %v\nstdout %q\nstderr %q", args, err, r.stdout, r.stderr)
	}
	return env, r
}

// answerOf is the one-CLI answer from `gig models <name> --json`, requiring
// exit 0.
func answerOf(t *testing.T, o opts, name string, extra ...string) (modelsAnswer, modelsEnvelope) {
	t.Helper()
	env, r := modelsJSON(t, o, append([]string{name}, extra...)...)
	if r.exit != 0 {
		t.Fatalf("gig models %s: exit %d, stderr %q", name, r.exit, r.stderr)
	}
	if len(env.Result) != 1 || env.Result[0].CLI != name {
		t.Fatalf("result = %+v, want one entry for %s", env.Result, name)
	}
	return env.Result[0], env
}

func findAnswer(t *testing.T, env modelsEnvelope, name string) modelsAnswer {
	t.Helper()
	for _, a := range env.Result {
		if a.CLI == name {
			return a
		}
	}
	t.Fatalf("no entry for %s in %+v", name, env.Result)
	return modelsAnswer{}
}

func modelIDs(rows []modelRow) []string {
	ids := []string{}
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	return ids
}

func rowOf(rows []modelRow, id string) *modelRow {
	for i := range rows {
		if rows[i].ID == id {
			return &rows[i]
		}
	}
	return nil
}

// entryFetchedAt reads fetched_at from a cache file.
func entryFetchedAt(t *testing.T, path string) time.Time {
	t.Helper()
	var e struct {
		FetchedAt string `json:"fetched_at"`
	}
	if err := json.Unmarshal([]byte(readFile(t, path)), &e); err != nil {
		t.Fatalf("%s is not JSON: %v", path, err)
	}
	at, err := time.Parse(time.RFC3339, e.FetchedAt)
	if err != nil {
		t.Fatalf("fetched_at %q: %v", e.FetchedAt, err)
	}
	return at
}

// --- cache: miss, hit, expiry, spec change, --refresh ---

func TestModels_MissThenHit(t *testing.T) {
	m := newModelsEnv(t)
	m.cli("x", m.good("x-disc"))

	first, env := answerOf(t, m.opts(), "x")
	if first.From != "discovered" || first.Discovery != "command" || first.FetchedAt == "" {
		t.Errorf("first call = %+v, want from discovered via command with fetched_at", first)
	}
	if m.runs("x-disc") != 1 {
		t.Errorf("discovery ran %d times, want 1", m.runs("x-disc"))
	}
	if !exists(m.cacheFile("x")) {
		t.Fatalf("no cache file at %s", m.cacheFile("x"))
	}
	if env.Schema != 1 || env.Sources != nil || len(env.Warnings) != 0 {
		t.Errorf("envelope = schema %d sources %s warnings %v", env.Schema, env.Sources, env.Warnings)
	}

	second, _ := answerOf(t, m.opts(), "x")
	if second.From != "cache" || second.FetchedAt != first.FetchedAt {
		t.Errorf("second call = %+v, want from cache with the first call's fetched_at", second)
	}
	if m.runs("x-disc") != 1 {
		t.Errorf("a fresh entry still ran discovery (%d runs)", m.runs("x-disc"))
	}
	if !reflect.DeepEqual(modelIDs(first.Models), modelIDs(second.Models)) {
		t.Errorf("hit models %v differ from miss models %v", modelIDs(second.Models), modelIDs(first.Models))
	}
}

func TestModels_ExpiryAtTwentyFourHours(t *testing.T) {
	m := newModelsEnv(t)
	script := m.good("x-disc")
	m.cli("x", script)

	m.writeEntry("x", script, 25*time.Hour)
	a, _ := answerOf(t, m.opts(), "x")
	if a.From != "discovered" || m.runs("x-disc") != 1 {
		t.Errorf("25 h old entry: from %q after %d runs, want a fresh discovery", a.From, m.runs("x-disc"))
	}
	if rowOf(a.Models, "m1") == nil {
		t.Errorf("models %v lack the discovered m1", modelIDs(a.Models))
	}

	m.writeEntry("x", script, 23*time.Hour)
	a, _ = answerOf(t, m.opts(), "x")
	if a.From != "cache" || m.runs("x-disc") != 1 {
		t.Errorf("23 h old entry: from %q after %d runs, want it served from cache", a.From, m.runs("x-disc"))
	}
	if rowOf(a.Models, "cached-model") == nil {
		t.Errorf("models %v lack the cached model", modelIDs(a.Models))
	}
}

func TestModels_ChangedDiscoverSpecIsAMiss(t *testing.T) {
	m := newModelsEnv(t)
	first := m.good("first-disc")
	m.cli("x", first)
	if a, _ := answerOf(t, m.opts(), "x"); a.From != "discovered" {
		t.Fatalf("first call from %q", a.From)
	}

	second := m.good("second-disc")
	m.cli("x", second) // same CLI, different discover.argv
	a, _ := answerOf(t, m.opts(), "x")
	if a.From != "discovered" || m.runs("second-disc") != 1 {
		t.Errorf("after the spec changed: from %q, new script ran %d times, want a miss", a.From, m.runs("second-disc"))
	}
}

func TestModels_RefreshReRunsDiscoveryAndRewritesTheEntry(t *testing.T) {
	m := newModelsEnv(t)
	script := m.good("x-disc")
	m.cli("x", script)
	m.writeEntry("x", script, time.Hour) // fresh
	old := entryFetchedAt(t, m.cacheFile("x"))

	a, _ := answerOf(t, m.opts(), "x", "--refresh")
	if a.From != "discovered" || m.runs("x-disc") != 1 {
		t.Errorf("--refresh: from %q after %d runs, want one discovery", a.From, m.runs("x-disc"))
	}
	if at := entryFetchedAt(t, m.cacheFile("x")); !at.After(old.Add(30 * time.Minute)) {
		t.Errorf("fetched_at %v was not rewritten (was %v)", at, old)
	}
	if rowOf(a.Models, "m1") == nil {
		t.Errorf("models %v lack the discovered m1", modelIDs(a.Models))
	}
}

func TestModels_RefreshLeavesACLIWithoutDiscoveryAlone(t *testing.T) {
	m := newModelsEnv(t)
	writeCLI(t, m.home, "plain", "description: plain\nstart: [plain]\n")
	a, env := answerOf(t, m.opts(), "plain", "--refresh")
	if a.From != "definition" || a.Discovery != "none" || len(env.Warnings) != 0 {
		t.Errorf("plain --refresh = %+v warnings %v", a, env.Warnings)
	}
	if m.runs("agy") != 0 {
		t.Errorf("--refresh for plain ran agy %d times", m.runs("agy"))
	}
}

// TestModels_AgyDiscoversThroughItsReader: agy's `models` output folds its
// effort variants into family rows, each with the levels it lists, and the
// definition's role models merge in without duplicates.
func TestModels_AgyDiscoversThroughItsReader(t *testing.T) {
	m := newModelsEnv(t)
	a, env := answerOf(t, m.opts(), "agy", "--refresh")
	if a.From != "discovered" || a.Discovery != "agy" || len(env.Warnings) != 0 || m.runs("agy") != 1 {
		t.Fatalf("agy --refresh = %+v warnings %v after %d runs", a, env.Warnings, m.runs("agy"))
	}
	if got := modelIDs(a.Models); !reflect.DeepEqual(got, []string{"gemini-4-carbon", "gemini-3.8-flash", "gemini-pro-orchestrator"}) {
		t.Fatalf("models = %v, want the three families and standalone models in agy's order", got)
	}
	carbon := rowOf(a.Models, "gemini-4-carbon")
	if carbon.Label != "Gemini 4 Carbon" || carbon.Source != "tool" || carbon.Default ||
		!reflect.DeepEqual(carbon.Efforts, []string{"low", "medium", "high"}) {
		t.Errorf("carbon row = %+v", carbon)
	}
	flash := rowOf(a.Models, "gemini-3.8-flash")
	if !reflect.DeepEqual(flash.Efforts, []string{"low", "high"}) {
		t.Errorf("3.8 flash row = %+v, want only the levels agy lists", flash)
	}
}

func TestModels_CachedOnly(t *testing.T) {
	for _, tc := range []struct {
		name, from string
		age        time.Duration
	}{
		{"fresh", "cache", time.Hour},
		{"expired", "stale-cache", 30 * time.Hour},
		{"future", "stale-cache", -time.Hour},
		{"missing", "definition", 0},
		{"different spec", "definition", 0},
		{"corrupt", "definition", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newModelsEnv(t)
			script := m.good("x-disc")
			m.cli("x", script)
			stateRoot := m.state
			path := m.cacheFile("x")
			var fetchedAt, warning string
			wantModels := []string{"def-model"}
			switch tc.name {
			case "missing":
				m.state = filepath.Join(m.state, "absent")
			case "different spec":
				m.writeEntry("x", script+"-old", time.Hour)
			case "corrupt":
				writeFile(t, path, "not JSON")
				warning = "ignoring the corrupt model cache entry " + path
			default:
				m.writeEntry("x", script, tc.age)
				fetchedAt = entryFetchedAt(t, path).Format(time.RFC3339)
				wantModels = []string{"cached-model", "def-model"}
			}

			before := snapshotFiles(t, stateRoot)
			env, r := modelsJSON(t, m.opts(), "x", "--cached")
			if r.exit != 0 || len(env.Result) != 1 {
				t.Fatalf("exit %d, stdout %q, stderr %q", r.exit, r.stdout, r.stderr)
			}
			a := findAnswer(t, env, "x")
			if a.Discovery != "command" || a.From != tc.from || a.FetchedAt != fetchedAt || !reflect.DeepEqual(modelIDs(a.Models), wantModels) {
				t.Errorf("answer = %+v, want command from %q at %q with %v", a, tc.from, fetchedAt, wantModels)
			}
			if warning == "" {
				if r.stderr != "" || len(env.Warnings) != 0 {
					t.Errorf("unexpected stderr %q and warnings %v", r.stderr, env.Warnings)
				}
			} else if !strings.Contains(r.stderr, warning) || len(env.Warnings) != 1 || !strings.Contains(env.Warnings[0], warning) {
				t.Errorf("stderr %q and warnings %v must name %q", r.stderr, env.Warnings, warning)
			}
			if exists(m.counter("x-disc")) {
				t.Error("--cached ran discovery")
			}
			if after := snapshotFiles(t, stateRoot); !reflect.DeepEqual(before, after) {
				t.Error("--cached changed the state directory")
			}
		})
	}
}

func TestModels_CachedOnlyHumanOutput(t *testing.T) {
	m := newModelsEnv(t)
	script := m.good("x-disc")
	m.cli("x", script)
	m.writeEntry("x", script, 30*time.Hour)

	summary := runEnv(t, m.opts(), "models", "--cached")
	if summary.exit != 0 || summary.stderr != wantModelsHint+"\n" {
		t.Fatalf("summary: %+v", summary)
	}
	if row := summaryRow(t, summary.stdout, "x"); !contains(row, "stale-cache") {
		t.Errorf("summary row = %v, want stale-cache", row)
	}
	if row := summaryRow(t, summary.stdout, "agy"); !contains(row, "definition") {
		t.Errorf("summary row = %v, want definition for agy (--cached, no cache entry)", row)
	}
	if m.runs("agy") != 0 {
		t.Errorf("--cached ran agy %d times", m.runs("agy"))
	}
	listing := runEnv(t, m.opts(), "models", "x", "--cached")
	if listing.exit != 0 || listing.stderr != "" || !strings.Contains(listing.stdout, "cached-model") || !strings.Contains(listing.stdout, "def-model") {
		t.Errorf("model listing: %+v", listing)
	}
}

func TestModels_CachedAndRefreshAreExclusive(t *testing.T) {
	m := newModelsEnv(t)
	r := runEnv(t, m.opts(), "models", "--cached", "--refresh")
	if r.exit != 2 || r.stdout != "" || !strings.Contains(r.stderr, "--cached cannot be combined with --refresh") {
		t.Errorf("conflicting flags: %+v", r)
	}
	env, r := modelsJSON(t, m.opts(), "nope", "--cached", "--refresh")
	if r.exit != 2 || env.Error == nil || env.Error.Code != "usage" || !strings.Contains(env.Error.Message, "--cached cannot be combined with --refresh") {
		t.Errorf("conflicting flags with unknown CLI: %+v", r)
	}
	if exists(filepath.Join(m.state, "gig")) {
		t.Error("conflicting flags created a state directory")
	}
}

func TestModels_CachedHelp(t *testing.T) {
	r := run(t, "models", "-h")
	if r.exit != 0 || !strings.Contains(r.stdout, "--cached") || !strings.Contains(r.stdout, "gig models --json --cached") {
		t.Errorf("help must document --cached and give an example: %+v", r)
	}
}

// --- where the cache lives ---

func TestModels_DefaultStateDirUnderHome(t *testing.T) {
	m := newModelsEnv(t)
	m.cli("x", m.good("x-disc"))
	o := opts{home: m.home, path: m.tools} // XDG_STATE_HOME unset
	answerOf(t, o, "x")
	want := filepath.Join(m.home, ".local", "state", "gig", "models", "x.json")
	if !exists(want) {
		t.Errorf("no cache file at %s", want)
	}
	if exists(m.cacheFile("x")) {
		t.Error("the cache went to the unrelated XDG_STATE_HOME directory")
	}
}

func TestModels_RelativeXDGStateHomeIsIgnored(t *testing.T) {
	m := newModelsEnv(t)
	m.cli("x", m.good("x-disc"))
	cwd := t.TempDir()
	o := opts{home: m.home, path: m.tools, dir: cwd, env: []string{"XDG_STATE_HOME=relative/state"}}
	answerOf(t, o, "x")
	if !exists(filepath.Join(m.home, ".local", "state", "gig", "models", "x.json")) {
		t.Error("a relative XDG_STATE_HOME was not ignored: no cache under $HOME/.local/state")
	}
	if exists(filepath.Join(cwd, "relative")) {
		t.Error("the cache was written relative to the working directory")
	}
}

func TestModels_ConfigRootIsStillFixed(t *testing.T) {
	m := newModelsEnv(t)
	m.cli("x", m.good("x-disc"))
	decoy := t.TempDir()
	writeFile(t, filepath.Join(decoy, "gig", "clis", "decoy.yaml"), "description: decoy\nstart: [decoy]\n")
	env, r := modelsJSON(t, m.opts("XDG_CONFIG_HOME="+decoy))
	if r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	got := []string{}
	for _, a := range env.Result {
		got = append(got, a.CLI)
	}
	if !reflect.DeepEqual(got, []string{"agy", "claude", "codex", "copilot", "kimi", "opencode", "pi", "x"}) {
		t.Errorf("CLIs = %v, want the HOME config's set (XDG_CONFIG_HOME must not move the config root)", got)
	}
}

// --- failures, slowness and fallbacks ---

func TestModels_OneFailingAndOneSlowCLIDoNotStopTheOthers(t *testing.T) {
	m := newModelsEnv(t)
	m.cli("a", m.script("a-disc", "echo boom >&2\nexit 1\n"))
	m.cli("b", m.script("b-disc", "sleep 10\n"))
	m.cli("c", m.good("c-disc"))

	start := time.Now()
	env, r := modelsJSON(t, m.opts())
	elapsed := time.Since(start)
	if r.exit != 0 {
		t.Fatalf("exit %d, stderr %q, want 0 while other CLIs answered", r.exit, r.stderr)
	}
	if elapsed > 5*time.Second {
		t.Errorf("took %v, want about one 3 s timeout, not the slow CLI's 10 s", elapsed)
	}

	c := findAnswer(t, env, "c")
	if c.From != "discovered" || rowOf(c.Models, "m1") == nil || rowOf(c.Models, "def-model") == nil {
		t.Errorf("c = %+v, want its discovered and definition models", c)
	}
	for _, name := range []string{"a", "b"} {
		a := findAnswer(t, env, name)
		if a.From != "definition" || a.FetchedAt != "" || !reflect.DeepEqual(modelIDs(a.Models), []string{"def-model"}) {
			t.Errorf("%s = %+v, want its definition models only", name, a)
		}
	}
	if len(env.Warnings) != 2 {
		t.Fatalf("warnings = %q, want one each for a and b", env.Warnings)
	}
	joined := strings.Join(env.Warnings, "\n")
	if !strings.Contains(joined, "a: model discovery failed") || !strings.Contains(joined, "b: model discovery failed") ||
		!strings.Contains(joined, "timed out after 3s") || !strings.Contains(joined, "showing the models in its definition") {
		t.Errorf("warnings do not say what failed:\n%s", joined)
	}
	for _, w := range env.Warnings {
		if !strings.Contains(r.stderr, "warning: "+w) {
			t.Errorf("warning %q is not on stderr:\n%s", w, r.stderr)
		}
	}
	if exists(m.cacheFile("a")) || exists(m.cacheFile("b")) {
		t.Error("a failed discovery was cached")
	}
	if !exists(m.cacheFile("c")) {
		t.Error("the successful discovery was not cached")
	}
}

func TestModels_FailureServesAnExpiredEntryAsStaleCache(t *testing.T) {
	m := newModelsEnv(t)
	script := m.script("x-disc", "exit 1\n")
	m.cli("x", script)
	m.writeEntry("x", script, 30*time.Hour)
	before := readFile(t, m.cacheFile("x"))

	a, env := answerOf(t, m.opts(), "x")
	if a.From != "stale-cache" || a.FetchedAt == "" || rowOf(a.Models, "cached-model") == nil {
		t.Errorf("answer = %+v, want the cached models as stale-cache", a)
	}
	if len(env.Warnings) != 1 || !strings.Contains(env.Warnings[0], "x: model discovery failed") ||
		!strings.Contains(env.Warnings[0], "using models cached at "+a.FetchedAt) {
		t.Errorf("warnings = %q", env.Warnings)
	}
	if readFile(t, m.cacheFile("x")) != before {
		t.Error("a failed discovery changed the cache entry")
	}
}

func TestModels_AnEntryForAnotherSpecIsNotServedStale(t *testing.T) {
	m := newModelsEnv(t)
	m.cli("x", m.script("x-disc", "exit 1\n"))
	m.writeEntryFor("x", `{"argv":["/somewhere/else"]}`, 30*time.Hour)
	env, r := modelsJSON(t, m.opts(), "x")
	if r.exit != 1 {
		t.Errorf("exit %d, want 1: the entry belongs to another discover spec and nothing answered", r.exit)
	}
	if len(env.Result) != 0 && env.Result[0].From == "stale-cache" {
		t.Errorf("served a stale entry written for a different spec: %+v", env.Result)
	}
}

func TestModels_FailuresAreNotCached(t *testing.T) {
	m := newModelsEnv(t)
	m.cli("x", m.script("x-disc", "echo not-json\n"))
	env, r := modelsJSON(t, m.opts(), "x")
	if r.exit != 1 {
		t.Fatalf("exit %d, want 1 (nothing answered)", r.exit)
	}
	if env.Error == nil {
		t.Errorf("stdout is not the error envelope: %s", r.stdout)
	}
	if exists(m.cacheFile("x")) {
		t.Error("a failed discovery wrote a cache file")
	}
	if got, _ := filepath.Glob(filepath.Join(m.state, "gig", "models", "*")); len(got) != 0 {
		t.Errorf("state dir holds %v after a failure", got)
	}
}

func TestModels_ACorruptEntryIsAMissWithAWarning(t *testing.T) {
	m := newModelsEnv(t)
	m.cli("x", m.good("x-disc"))
	writeFile(t, m.cacheFile("x"), "{not json")
	a, env := answerOf(t, m.opts(), "x")
	if a.From != "discovered" || m.runs("x-disc") != 1 {
		t.Errorf("from %q after %d runs, want a re-discovery", a.From, m.runs("x-disc"))
	}
	if len(env.Warnings) != 1 || !strings.Contains(env.Warnings[0], m.cacheFile("x")) {
		t.Errorf("warnings = %q, want one naming the corrupt cache file", env.Warnings)
	}
	var e struct{ Schema int }
	if err := json.Unmarshal([]byte(readFile(t, m.cacheFile("x"))), &e); err != nil || e.Schema != 1 {
		t.Errorf("the corrupt entry was not replaced by a valid one: %v", err)
	}
}

func TestModels_AnUnwritableStateDirWarnsAndStillAnswers(t *testing.T) {
	m := newModelsEnv(t)
	m.cli("x", m.good("x-disc"))
	blocker := writeFile(t, filepath.Join(t.TempDir(), "not-a-dir"), "x")
	a, env := answerOf(t, opts{home: m.home, path: m.tools, env: []string{"XDG_STATE_HOME=" + blocker}}, "x")
	if a.From != "discovered" || rowOf(a.Models, "m1") == nil {
		t.Errorf("answer = %+v, want the discovered models despite the cache failure", a)
	}
	if len(env.Warnings) == 0 || !strings.Contains(strings.Join(env.Warnings, "\n"), "cache") {
		t.Errorf("warnings = %q, want one about the cache", env.Warnings)
	}
}

// --- the fallback to definition models, and the merge ---

func TestModels_ACLIWithoutDiscoveryListsItsDefinitionModels(t *testing.T) {
	m := newModelsEnv(t)
	writeCLI(t, m.home, "plain", `description: plain CLI
start: [plain]
roles:
  worker: { model: zz-model }
  fast: { model: aa-model }
`)
	a, env := answerOf(t, m.opts(), "plain")
	if a.Discovery != "none" || a.From != "definition" || a.FetchedAt != "" {
		t.Errorf("plain = %+v", a)
	}
	if len(env.Warnings) != 0 {
		t.Errorf("warnings = %q, want none for a CLI that has no discovery", env.Warnings)
	}
	if !reflect.DeepEqual(modelIDs(a.Models), []string{"aa-model", "zz-model"}) {
		t.Errorf("models = %v, want the definition's models sorted", modelIDs(a.Models))
	}
	for _, row := range a.Models {
		if row.Source != "definition" || row.Default || row.Label != row.ID || row.Efforts == nil || len(row.Efforts) != 0 {
			t.Errorf("row = %+v, want source definition, label = id, efforts []", row)
		}
	}
	if got, _ := filepath.Glob(filepath.Join(m.state, "*")); len(got) != 0 {
		t.Errorf("a CLI with no discovery created %v under the state dir", got)
	}
}

func TestModels_MergesDefinitionModelsWithDiscoveredOnes(t *testing.T) {
	m := newModelsEnv(t)
	m.cli("x", m.good("x-disc"))
	a, _ := answerOf(t, m.opts(), "x")
	if got := modelIDs(a.Models); !reflect.DeepEqual(got, []string{"m1", "m2", "def-model"}) {
		t.Fatalf("models = %v, want discovered rows in order, then definition-only rows", got)
	}
	m1, m2, def := rowOf(a.Models, "m1"), rowOf(a.Models, "m2"), rowOf(a.Models, "def-model")
	if m1.Label != "Model One" || !reflect.DeepEqual(m1.Efforts, []string{"low", "high"}) || !m1.Default || m1.Source != "tool" {
		t.Errorf("m1 = %+v", m1)
	}
	if m2.Label != "m2" || !reflect.DeepEqual(m2.Efforts, []string{"low", "medium", "high"}) || m2.Default || m2.Source != "tool" {
		t.Errorf("m2 = %+v, want label = id and efforts from the definition's can.effort", m2)
	}
	if def.Source != "definition" || def.Default || !reflect.DeepEqual(def.Efforts, []string{"low", "medium", "high"}) {
		t.Errorf("def-model = %+v", def)
	}
}

func TestModels_TheShippedReadersRunThroughTheBinary(t *testing.T) {
	m := newModelsEnv(t)
	writeFile(t, filepath.Join(m.home, ".claude", "settings.json"), `{"model":"opus"}`)
	env, r := modelsJSON(t, m.opts())
	if r.exit != 0 || len(env.Warnings) != 0 {
		t.Fatalf("exit %d, warnings %q, stderr %q", r.exit, env.Warnings, r.stderr)
	}
	claude := findAnswer(t, env, "claude")
	if claude.Discovery != "claude" || claude.From != "discovered" {
		t.Errorf("claude = %+v", claude)
	}
	opus := rowOf(claude.Models, "opus")
	if opus == nil || !opus.Default || !reflect.DeepEqual(opus.Efforts, []string{"low", "medium", "high", "xhigh", "max"}) {
		t.Errorf("opus = %+v, want the settings default with claude's can.effort", opus)
	}
	codex := findAnswer(t, env, "codex")
	fake := rowOf(codex.Models, "fake-codex")
	if codex.Discovery != "codex" || fake == nil || fake.Label != "Fake Codex" || !reflect.DeepEqual(fake.Efforts, []string{"low", "high"}) {
		t.Errorf("codex = %+v", codex)
	}
	if rowOf(codex.Models, "gpt-6.3-astra") == nil {
		t.Errorf("codex models %v lack the definition's gpt-6.3-astra", modelIDs(codex.Models))
	}
	kimi := findAnswer(t, env, "kimi")
	if kimi.Discovery != "kimi" || kimi.From != "discovered" {
		t.Errorf("kimi = %+v", kimi)
	}
}

// --- exit codes and arguments ---

func TestModels_NoCLIAnsweredExitsOneWithTheErrorEnvelope(t *testing.T) {
	m := newModelsEnv(t)
	m.cli("a", m.script("a-disc", "echo broke >&2\nexit 1\n"))
	env, r := modelsJSON(t, m.opts(), "a")
	if r.exit != 1 {
		t.Fatalf("exit %d, want 1", r.exit)
	}
	if env.Error == nil || env.Error.Code != "operational" || !strings.Contains(env.Error.Message, "a") {
		t.Errorf("stdout = %s, want the operational error envelope naming a", r.stdout)
	}
	lines := strings.Split(strings.TrimRight(r.stderr, "\n"), "\n")
	if last := lines[len(lines)-1]; !strings.HasPrefix(last, "gig: ") || !strings.Contains(last, "a") {
		t.Errorf("stderr = %q, want its last line to be `gig: <message>` naming a", r.stderr)
	}

	// The same CLI beside one that answers is a warning, not a failure.
	env, r = modelsJSON(t, m.opts())
	if r.exit != 0 {
		t.Fatalf("bare gig models: exit %d, stderr %q", r.exit, r.stderr)
	}
	if a := findAnswer(t, env, "a"); a.From != "definition" || rowOf(a.Models, "def-model") == nil {
		t.Errorf("a = %+v, want its definition models", a)
	}
	if len(env.Warnings) != 1 || !strings.Contains(env.Warnings[0], "a: model discovery failed") {
		t.Errorf("warnings = %q", env.Warnings)
	}
}

// When nothing answered, the warnings every CLI raised (a corrupt cache entry,
// an unwritable cache dir) still reach stderr, before the error.
func TestModels_NoCLIAnsweredStillPrintsEachCLIsWarnings(t *testing.T) {
	m := newModelsEnv(t)
	m.cli("a", m.script("a-disc", "exit 1\n"))
	writeFile(t, m.cacheFile("a"), "{not json")
	r := runEnv(t, m.opts(), "models", "a")
	if r.exit != 1 || r.stdout != "" {
		t.Fatalf("exit %d, stdout %q", r.exit, r.stdout)
	}
	lines := strings.Split(strings.TrimRight(r.stderr, "\n"), "\n")
	if !strings.Contains(r.stderr, "warning: ") || !strings.Contains(r.stderr, m.cacheFile("a")) {
		t.Errorf("stderr = %q, want the corrupt-cache warning naming %s", r.stderr, m.cacheFile("a"))
	}
	if last := lines[len(lines)-1]; !strings.HasPrefix(last, "gig: ") {
		t.Errorf("last line = %q, want the error after the warnings", last)
	}
	env, jr := modelsJSON(t, m.opts(), "a")
	if jr.exit != 1 || env.Error == nil || len(env.Warnings) != 0 {
		t.Errorf("--json: exit %d, stdout %s, want only the error envelope", jr.exit, jr.stdout)
	}
	if !strings.Contains(jr.stderr, m.cacheFile("a")) {
		t.Errorf("--json stderr = %q, want the warnings there too", jr.stderr)
	}
}

func TestModels_NoCLIAnsweredWithoutJSONPrintsNothingOnStdout(t *testing.T) {
	m := newModelsEnv(t)
	m.cli("a", m.script("a-disc", "exit 1\n"))
	r := runEnv(t, m.opts(), "models", "a")
	if r.exit != 1 || r.stdout != "" || !strings.Contains(r.stderr, "gig: ") {
		t.Errorf("exit %d, stdout %q, stderr %q", r.exit, r.stdout, r.stderr)
	}
}

func TestModels_UnknownCLIExitsOneWithWhoCLIsMessage(t *testing.T) {
	m := newModelsEnv(t)
	r := runEnv(t, m.opts(), "models", "nope")
	const want = `unknown CLI "nope" (known: agy, claude, codex, copilot, kimi, opencode, pi)`
	if r.exit != 1 || r.stdout != "" || !strings.Contains(r.stderr, want) {
		t.Errorf("exit %d, stdout %q, stderr %q, want exit 1 with %q", r.exit, r.stdout, r.stderr, want)
	}
	who := runEnv(t, m.opts(), "who", "--cli", "nope")
	if !strings.Contains(who.stderr, want) {
		t.Fatalf("gig who --cli no longer says %q: %q", want, who.stderr)
	}
	env, r := modelsJSON(t, m.opts(), "nope")
	if r.exit != 1 || env.Error == nil || env.Error.Code != "operational" {
		t.Errorf("--json: exit %d, stdout %s", r.exit, r.stdout)
	}
}

func TestModels_UsageErrorsExitTwo(t *testing.T) {
	m := newModelsEnv(t)
	for _, args := range [][]string{{"models", "a", "b"}, {"models", "--bogus"}} {
		r := runEnv(t, m.opts(), args...)
		if r.exit != 2 || r.stdout != "" || !strings.HasPrefix(r.stderr, "gig: ") {
			t.Errorf("gig %v: exit %d, stdout %q, stderr %q", args, r.exit, r.stdout, r.stderr)
		}
	}
	env, r := modelsJSON(t, m.opts(), "a", "b")
	if r.exit != 2 || env.Error == nil || env.Error.Code != "usage" {
		t.Errorf("--json with two arguments: exit %d, stdout %s", r.exit, r.stdout)
	}
}

func TestModels_NoHomeExitsOne(t *testing.T) {
	r := runEnv(t, opts{noHome: true}, "models")
	if r.exit != 1 || !strings.Contains(r.stderr, "$HOME") {
		t.Errorf("exit %d, stderr %q", r.exit, r.stderr)
	}
}

// --- human output and help ---

func TestModels_HumanTable(t *testing.T) {
	m := newModelsEnv(t)
	m.cli("x", m.good("x-disc"))
	r := runEnv(t, m.opts(), "models", "x")
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	lines := strings.Split(strings.TrimRight(r.stdout, "\n"), "\n")
	if len(lines) != 4 {
		t.Fatalf("want a header and 3 model rows, got %d lines:\n%s", len(lines), r.stdout)
	}
	header := strings.Fields(lines[0])
	if len(header) < 5 || !reflect.DeepEqual(header[:5], []string{"CLI", "MODEL", "LABEL", "EFFORTS", "SOURCE"}) {
		t.Fatalf("header = %q, want it to start with CLI MODEL LABEL EFFORTS SOURCE", lines[0])
	}
	col := strings.Index(lines[0], "MODEL")
	for _, l := range lines[1:] {
		if strings.Fields(l)[0] != "x" || len(l) <= col || l[col-1] != ' ' || l[col] == ' ' {
			t.Errorf("row %q is not aligned under the header %q", l, lines[0])
		}
	}
	m1, m2 := strings.Fields(lines[1]), strings.Fields(lines[2])
	if m1[1] != "m1" || m1[len(m1)-1] != "*" || !contains(m1, "low,high") {
		t.Errorf("default row = %q, want model m1, efforts low,high and a trailing * mark", lines[1])
	}
	if m2[1] != "m2" || m2[len(m2)-1] == "*" || !contains(m2, "low,medium,high") {
		t.Errorf("m2 row = %q, want efforts low,medium,high and no default mark", lines[2])
	}

	writeCLI(t, m.home, "plain", "description: plain CLI\nstart: [plain]\nroles:\n  worker: { model: zz-model }\n")
	plain := runEnv(t, m.opts(), "models", "plain")
	if plain.exit != 0 || !strings.Contains(plain.stdout, "-") {
		t.Errorf("plain table has no `-` for empty efforts:\n%s", plain.stdout)
	}
}

// --- the bare form: one summary row per CLI, and a hint on stderr ---

// wantModelsHint is the one line a bare `gig models` adds on stderr.
const wantModelsHint = "gig models <cli> lists a CLI's models"

// summaryRow is the fields of name's row in a `gig models` summary.
func summaryRow(t *testing.T, stdout, name string) []string {
	t.Helper()
	for _, line := range strings.Split(stdout, "\n") {
		if f := strings.Fields(line); len(f) > 0 && f[0] == name {
			return f
		}
	}
	t.Fatalf("no row for %s in:\n%s", name, stdout)
	return nil
}

func TestModels_BareFormIsOneSummaryRowPerCLI(t *testing.T) {
	m := newModelsEnv(t)
	m.cli("x", m.good("x-disc"))

	first := runEnv(t, m.opts(), "models")
	want := "CLI        MODELS   DEFAULT                                SOURCE\n" +
		"agy        3        -                                      discovered\n" +
		"claude     4        -                                      discovered\n" +
		"codex      4        -                                      discovered\n" +
		"copilot    2        claude-sonnet-5                        discovered\n" +
		"kimi       0        -                                      discovered\n" +
		"opencode   2        openrouter/anthropic/claude-sonnet-5   discovered\n" +
		"pi         3        -                                      discovered\n" +
		"x          3        m1                                     discovered\n"
	if first.exit != 0 || first.stdout != want {
		t.Errorf("exit %d, stdout:\n%s\nwant:\n%s", first.exit, first.stdout, want)
	}
	if first.stderr != wantModelsHint+"\n" {
		t.Errorf("stderr = %q, want exactly the hint line", first.stderr)
	}

	second := runEnv(t, m.opts(), "models")
	want = "CLI        MODELS   DEFAULT                                SOURCE\n" +
		"agy        3        -                                      cache\n" +
		"claude     4        -                                      cache\n" +
		"codex      4        -                                      cache\n" +
		"copilot    2        claude-sonnet-5                        cache\n" +
		"kimi       0        -                                      cache\n" +
		"opencode   2        openrouter/anthropic/claude-sonnet-5   cache\n" +
		"pi         3        -                                      cache\n" +
		"x          3        m1                                     cache\n"
	if second.exit != 0 || second.stdout != want || second.stderr != wantModelsHint+"\n" {
		t.Errorf("second call: exit %d, stderr %q, stdout:\n%s\nwant:\n%s", second.exit, second.stderr, second.stdout, want)
	}
}

// MODELS is the number of models `gig models <cli>` lists, however many that
// is: a long catalogue is still one row.
func TestModels_SummaryCountsWhatTheNamedFormLists(t *testing.T) {
	m := newModelsEnv(t)
	var rows []string
	for i := 1; i <= 30; i++ {
		rows = append(rows, fmt.Sprintf(`{"id":"big-%02d"}`, i))
	}
	m.cli("big", m.script("big-disc", "cat <<'EOF'\n["+strings.Join(rows, ",")+"]\nEOF\n"))

	r := runEnv(t, m.opts(), "models")
	if r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	if lines := strings.Split(strings.TrimRight(r.stdout, "\n"), "\n"); len(lines) != 9 {
		t.Fatalf("want a header and one row for each of 8 CLIs, got %d lines:\n%s", len(lines), r.stdout)
	}
	for _, name := range []string{"agy", "big", "claude", "codex", "copilot", "kimi", "opencode", "pi"} {
		a, _ := answerOf(t, m.opts(), name)
		if row := summaryRow(t, r.stdout, name); row[1] != strconv.Itoa(len(a.Models)) {
			t.Errorf("%s: MODELS = %s, want %d, the models `gig models %s --json` lists", name, row[1], len(a.Models), name)
		}
	}
	if row := summaryRow(t, r.stdout, "big"); row[1] != "31" {
		t.Errorf("big row = %q, want 31 models (30 discovered and the definition's)", row)
	}
}

func TestModels_SummaryKeepsARowForAFailedCLI(t *testing.T) {
	m := newModelsEnv(t)
	m.cli("a", m.script("a-disc", "echo broke >&2\nexit 1\n"))
	r := runEnv(t, m.opts(), "models")
	if r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	if row := summaryRow(t, r.stdout, "a"); !reflect.DeepEqual(row, []string{"a", "1", "-", "definition"}) {
		t.Errorf("a row = %q, want its one definition model, no default, from definition", row)
	}
	lines := strings.Split(strings.TrimRight(r.stderr, "\n"), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "warning: a: model discovery failed") || lines[1] != wantModelsHint {
		t.Errorf("stderr = %q, want a's warning and then the hint as the last line", r.stderr)
	}
}

func TestModels_SummaryKeepsADefaultWithALineBreakOnOneRow(t *testing.T) {
	m := newModelsEnv(t)
	m.cli("odd", m.script("odd-disc", `printf '%s\n' '[{"id":"bad\nid","default":true}]'`+"\n"))
	r := runEnv(t, m.opts(), "models")
	if r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	if lines := strings.Split(strings.TrimRight(r.stdout, "\n"), "\n"); len(lines) != 9 {
		t.Fatalf("want a header and one row for each of 8 CLIs, got %d lines:\n%s", len(lines), r.stdout)
	}
	if row := summaryRow(t, r.stdout, "odd"); !reflect.DeepEqual(row, []string{"odd", "2", `bad\nid`, "discovered"}) {
		t.Errorf("odd row = %q, want the line break shown escaped", row)
	}
}

func TestModels_SummaryShowsAStaleCacheSource(t *testing.T) {
	m := newModelsEnv(t)
	script := m.script("a-disc", "exit 1\n")
	m.cli("a", script)
	m.writeEntry("a", script, 25*time.Hour)
	r := runEnv(t, m.opts(), "models")
	if row := summaryRow(t, r.stdout, "a"); r.exit != 0 || !reflect.DeepEqual(row, []string{"a", "2", "-", "stale-cache"}) {
		t.Errorf("exit %d, a row = %q, want the cached and the definition model from stale-cache", r.exit, row)
	}
}

func TestModels_RefreshStillPrintsTheSummary(t *testing.T) {
	m := newModelsEnv(t)
	m.cli("x", m.good("x-disc"))
	runEnv(t, m.opts(), "models")
	r := runEnv(t, m.opts(), "models", "--refresh")
	if r.exit != 0 || m.runs("x-disc") != 2 {
		t.Fatalf("exit %d, discovery ran %d times, want 2", r.exit, m.runs("x-disc"))
	}
	if row := summaryRow(t, r.stdout, "x"); !reflect.DeepEqual(row, []string{"x", "3", "m1", "discovered"}) {
		t.Errorf("x row = %q, want a freshly discovered summary row", row)
	}
	if !strings.HasPrefix(r.stdout, "CLI ") || !strings.Contains(r.stdout, "MODELS") || !strings.HasSuffix(r.stderr, wantModelsHint+"\n") {
		t.Errorf("--refresh did not print the summary and the hint:\nstdout %s\nstderr %q", r.stdout, r.stderr)
	}
}

// When nothing answered there is no summary and no hint. A bare `gig models`
// can only get there when user files replace every shipped definition.
func TestModels_BareFormWithNoCLIAnsweringExitsOneWithoutAHint(t *testing.T) {
	m := newModelsEnv(t)
	fail := m.script("fail-disc", "exit 1\n")
	shipped := []string{"agy", "claude", "codex", "copilot", "kimi", "opencode", "pi"}
	for _, name := range shipped {
		m.cli(name, fail)
	}
	r := runEnv(t, m.opts(), "models")
	if r.exit != 1 || r.stdout != "" || strings.Contains(r.stderr, wantModelsHint) {
		t.Fatalf("exit %d, stdout %q, stderr %q, want exit 1, no stdout and no hint", r.exit, r.stdout, r.stderr)
	}
	lines := strings.Split(strings.TrimRight(r.stderr, "\n"), "\n")
	last := lines[len(lines)-1]
	if !strings.HasPrefix(last, "gig: no CLI answered: ") {
		t.Fatalf("last line = %q, want the no-CLI-answered error", last)
	}
	for _, name := range shipped {
		if !strings.Contains(last, name+": ") {
			t.Errorf("error %q does not name %s", last, name)
		}
	}
	env, jr := modelsJSON(t, m.opts())
	if jr.exit != 1 || env.Error == nil || env.Error.Code != "operational" || strings.Contains(jr.stderr, wantModelsHint) {
		t.Errorf("--json: exit %d, stdout %s, stderr %q", jr.exit, jr.stdout, jr.stderr)
	}
}

// --- what the bare form's change must leave alone ---

func TestModels_NamedFormStillPrintsThePerModelTable(t *testing.T) {
	m := newModelsEnv(t)
	r := runEnv(t, m.opts(), "models", "codex")
	const want = "CLI     MODEL           LABEL           EFFORTS                 SOURCE       DEFAULT\n" +
		"codex   fake-codex      Fake Codex      low,high                tool\n" +
		"codex   gpt-5.6-luna    gpt-5.6-luna    low,medium,high,xhigh   definition\n" +
		"codex   gpt-5.6-sol     gpt-5.6-sol     low,medium,high,xhigh   definition\n" +
		"codex   gpt-6.3-astra   gpt-6.3-astra   low,medium,high,xhigh   definition\n"
	if r.exit != 0 || r.stdout != want || r.stderr != "" {
		t.Errorf("exit %d, stderr %q (want none: the hint is the summary's), stdout:\n%s\nwant:\n%s", r.exit, r.stderr, r.stdout, want)
	}
}

// goldenJSON is testdata/<name> with each {{fetched:<cli>}} replaced by the
// fetched_at of that CLI's cache entry, the only text in it that varies.
func (m *modelsEnv) goldenJSON(name string, cached ...string) string {
	m.t.Helper()
	doc := readFile(m.t, filepath.Join("testdata", name))
	for _, cli := range cached {
		at := entryFetchedAt(m.t, m.cacheFile(cli)).UTC().Format(time.RFC3339)
		doc = strings.ReplaceAll(doc, "{{fetched:"+cli+"}}", at)
	}
	return doc
}

// The JSON forms are what tools parse: byte for byte what they were before the
// bare human form became a summary. Every discovering CLI is served from a
// cache entry the test wrote, so no timestamp comes from the clock.
func TestModels_JSONFormsAreByteForByteUnchanged(t *testing.T) {
	m := newModelsEnv(t)
	readers := []string{"agy", "claude", "codex", "kimi", "pi"}
	for _, name := range readers {
		m.writeEntryFor(name, fmt.Sprintf(`{"reader":%q}`, name), time.Hour)
	}
	for _, name := range []string{"copilot", "opencode"} {
		m.writeEntryFor(name, `{"reader":"acp"}`, time.Hour)
		readers = append(readers, name)
	}
	// Read what the test seeded before gig runs, so a gig that rewrote an
	// entry's timestamp could not make the comparison agree with itself.
	want := map[string]string{}
	for _, golden := range []string{"models-all.json", "models-codex.json"} {
		want[golden] = m.goldenJSON(golden, readers...)
	}
	for _, tc := range []struct {
		golden string
		args   []string
	}{
		{"models-all.json", []string{"models", "--json"}},
		{"models-codex.json", []string{"models", "codex", "--json"}},
	} {
		r := runEnv(t, m.opts(), tc.args...)
		if r.exit != 0 || r.stdout != want[tc.golden] {
			t.Errorf("gig %v: exit %d, stdout differs from testdata/%s:\n%s", tc.args, r.exit, tc.golden, r.stdout)
		}
		if r.stderr != "" {
			t.Errorf("gig %v: stderr = %q, want none (no hint with --json)", tc.args, r.stderr)
		}
	}
	if m.runs("codex") != 0 {
		t.Errorf("a fresh cache entry still ran codex %d times", m.runs("codex"))
	}
}

func TestModels_HelpFollowsTheStandard(t *testing.T) {
	r := run(t, "models", "--help")
	if r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	flat := strings.Join(strings.Fields(r.stdout), " ")
	if !strings.Contains(r.stdout, "  gig models codex\n") {
		t.Errorf("models --help lacks the example `gig models codex`:\n%s", r.stdout)
	}
	for _, want := range []string{"--refresh", "--json", "24 hours", "who, start or run", "Exit codes", "Examples:", "gig models",
		"one summary row per CLI"} {
		if !strings.Contains(flat, want) {
			t.Errorf("models --help lacks %q:\n%s", want, r.stdout)
		}
	}
	if strings.Index(r.stdout, "Flags:") > strings.Index(r.stdout, "Examples:") {
		t.Errorf("Examples must come after Flags:\n%s", r.stdout)
	}
}

// --- no discovery on the resolve path (Constitution III) ---

// TestResolvePathNeverDiscoversOrReadsTheCache is the guarantee the plan asks
// to assert: a CLI whose discovery would write a marker file, and a corrupt
// cache entry for it under the state dir. who, start, run (and every other
// command) must neither run the marker nor touch the state dir; `gig models`
// does, which proves the probe can see discovery.
func TestResolvePathNeverDiscoversOrReadsTheCache(t *testing.T) {
	f := newFake(t)
	marker := filepath.Join(t.TempDir(), "marker")
	scripts := t.TempDir()
	disco := filepath.Join(scripts, "disco.sh")
	writeFile(t, disco, "#!/bin/sh\necho ran >> "+marker+"\necho '[]'\n")
	if err := os.Chmod(disco, 0o755); err != nil {
		t.Fatal(err)
	}
	f.cli("disc", "stdin", fmt.Sprintf("discover: { argv: [%q] }\n", disco))

	state := t.TempDir()
	corrupt := writeFile(t, filepath.Join(state, "gig", "models", "disc.json"), "{this is not json")
	snapshot := func() string {
		var b strings.Builder
		filepath.Walk(state, func(p string, info os.FileInfo, err error) error {
			if err == nil {
				data, _ := os.ReadFile(p)
				fmt.Fprintf(&b, "%s %v %s\n", p, info.IsDir(), data)
			}
			return nil
		})
		return b.String()
	}
	before := snapshot()
	o := f.opts("XDG_STATE_HOME=" + state)
	o.stdin = "a prompt\n"

	commands := [][]string{
		{"who", "--cli", "disc"},
		{"who", "--cli", "disc", "--json"},
		{"start", "--cli", "disc"},
		{"run", "--cli", "disc"},
		{"clis"},
		{"clis", "show", "disc"},
		{"preset", "ls"},
		{"role", "ls"},
		{"hook", "ls"},
	}
	for _, args := range commands {
		r := runEnv(t, o, args...)
		if r.exit != 0 {
			t.Errorf("gig %v: exit %d, stderr %q", args, r.exit, r.stderr)
		}
		if strings.Contains(strings.ToLower(r.stderr), "cache") || strings.Contains(strings.ToLower(r.stderr), "discover") {
			t.Errorf("gig %v printed a cache or discovery warning: %q", args, r.stderr)
		}
		if exists(marker) {
			t.Fatalf("gig %v ran model discovery", args)
		}
		if after := snapshot(); after != before {
			t.Fatalf("gig %v touched the state dir:\nbefore:\n%s\nafter:\n%s", args, before, after)
		}
	}
	if got := readFile(t, corrupt); got != "{this is not json" {
		t.Errorf("the corrupt cache file was changed: %q", got)
	}

	// The probe works: gig models runs the same discovery, past the corrupt entry.
	r := runEnv(t, o, "models", "disc")
	if r.exit != 0 {
		t.Fatalf("gig models disc: exit %d, stderr %q", r.exit, r.stderr)
	}
	if !exists(marker) {
		t.Error("gig models did not run discovery, so this test cannot detect it")
	}
}

// Only the models command may import the models package: the resolver, the
// launcher and the hooks reach neither discovery nor the cache.
func TestOnlyTheModelsCommandImportsTheModelsPackage(t *testing.T) {
	cmd := exec.Command("go", "list", "-f", "{{.ImportPath}} {{join .Imports \" \"}}", "./...")
	cmd.Dir = filepath.Join("..", "..")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	const pkg = "github.com/sahil87/gig/internal/models"
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		fields := strings.Fields(line)
		for _, imp := range fields[1:] {
			if imp == pkg && fields[0] != "github.com/sahil87/gig/cmd/gig" {
				t.Errorf("%s imports the models package", fields[0])
			}
		}
	}
	deps := exec.Command("go", "list", "-deps", "./internal/resolve", "./internal/launch", "./internal/hooks")
	deps.Dir = filepath.Join("..", "..")
	depOut, err := deps.Output()
	if err != nil {
		t.Fatalf("go list -deps: %v", err)
	}
	if strings.Contains(string(depOut), pkg) {
		t.Error("internal/resolve, internal/launch or internal/hooks depends on internal/models")
	}
}

func TestModels_ACPDiscoveryCopilotAndOpenCode(t *testing.T) {
	m := newModelsEnv(t)

	cp, env := answerOf(t, m.opts(), "copilot", "--refresh")
	if cp.Discovery != "acp" || cp.From != "discovered" || len(env.Warnings) != 0 {
		t.Fatalf("copilot --refresh = %+v warnings=%v", cp, env.Warnings)
	}
	if got := modelIDs(cp.Models); !reflect.DeepEqual(got, []string{"claude-sonnet-5", "gpt-5.4"}) {
		t.Errorf("copilot models = %v", got)
	}
	if r := rowOf(cp.Models, "claude-sonnet-5"); r == nil || !r.Default {
		t.Errorf("copilot default row = %+v", r)
	}
	if m.runs("copilot") != 1 {
		t.Errorf("copilot ran %d times, want 1", m.runs("copilot"))
	}

	cpCached, _ := answerOf(t, m.opts(), "copilot", "--cached")
	if cpCached.From != "cache" || m.runs("copilot") != 1 {
		t.Errorf("copilot --cached = %+v runs=%d, want cache without re-spawning", cpCached, m.runs("copilot"))
	}

	oc, env := answerOf(t, m.opts(), "opencode", "--refresh")
	if oc.Discovery != "acp" || oc.From != "discovered" || len(env.Warnings) != 0 {
		t.Fatalf("opencode --refresh = %+v warnings=%v", oc, env.Warnings)
	}
	if got := modelIDs(oc.Models); !reflect.DeepEqual(got, []string{"openrouter/anthropic/claude-sonnet-5", "openai/gpt-5.4"}) {
		t.Errorf("opencode models = %v", got)
	}
	if r := rowOf(oc.Models, "openrouter/anthropic/claude-sonnet-5"); r == nil || !r.Default || !reflect.DeepEqual(r.Efforts, []string{"low", "high"}) {
		t.Errorf("opencode default row = %+v", r)
	}

	// Empty ACP model list fails open with warning and does not poison cache.
	m.fakeACP("copilot", `{"sessionId":"cp_empty","configOptions":[]}`)
	_, failRes := modelsJSON(t, m.opts(), "copilot", "--refresh")
	if failRes.exit != 0 {
		t.Fatalf("expected fail-open exit 0 via stale cache fallback, got %d stderr=%q", failRes.exit, failRes.stderr)
	}
	if !strings.Contains(failRes.stderr, "no models") {
		t.Errorf("expected no-models warning on stderr, got %q", failRes.stderr)
	}

	// Resolve path (who) never runs ACP discovery.
	beforeRuns := m.runs("opencode")
	whoRes := runEnv(t, m.opts(), "who", "worker", "-c", "opencode", "--json")
	if whoRes.exit != 0 {
		t.Fatalf("who failed: %+v", whoRes)
	}
	if m.runs("opencode") != beforeRuns {
		t.Errorf("gig who ran opencode ACP discovery (%d -> %d)", beforeRuns, m.runs("opencode"))
	}
}
