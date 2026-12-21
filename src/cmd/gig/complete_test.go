package main

import (
	"encoding/json"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// completion runs Cobra's request command and reads the final directive line.
func completion(t *testing.T, o opts, request string, args ...string) ([]string, string, result) {
	t.Helper()
	r := runEnv(t, o, append([]string{request}, args...)...)
	lines := strings.Split(strings.TrimSuffix(r.stdout, "\n"), "\n")
	directive := lines[len(lines)-1]
	if !strings.HasPrefix(directive, ":") {
		t.Fatalf("%s %q: missing directive in stdout %q (exit %d, stderr %q)", request, args, r.stdout, r.exit, r.stderr)
	}
	return lines[:len(lines)-1], directive, r
}

func checkCompletion(t *testing.T, o opts, want []string, directive string, args ...string) {
	t.Helper()
	checkCompletionRequest(t, o, "__complete", want, directive, args...)
}

func checkCompletionRequest(t *testing.T, o opts, request string, want []string, directive string, args ...string) {
	t.Helper()
	names, gotDirective, r := completion(t, o, request, args...)
	if !slices.Equal(names, want) || gotDirective != directive || r.exit != 0 {
		t.Errorf("%s %q: got %q %s (exit %d, stderr %q), want %q %s (exit 0)", request, args, names, gotDirective, r.exit, r.stderr, want, directive)
	}
	checkCompletionStderr(t, r)
}

func checkCompletionStderr(t *testing.T, r result) {
	t.Helper()
	if stderr := r.stderr; stderr != "" && (!strings.HasPrefix(stderr, "Completion ended with directive: ") || strings.Count(stderr, "\n") != 1) {
		t.Errorf("unexpected completion stderr: %q", stderr)
	}
}

var completionRootCommands = []string{"alias", "auth", "chat", "clis", "completion", "context", "doctor", "help", "hooks", "mcp", "models", "preset", "quota", "role", "run", "skill", "skills", "start", "switch", "update", "who"}

func TestComplete_ChatReferencesAndCLIs(t *testing.T) {
	o := opts{env: isolatedPATH(t)}
	// The positional chat argument offers <cli>: for CLIs with a locator, with
	// no space so the id follows the colon immediately.
	checkCompletion(t, o, []string{"agy:", "claude:", "codex:", "copilot:", "kimi:", "opencode:", "pi:"}, ":6", "chat", "path", "")
	// Only the reference position completes; later words complete nothing.
	checkCompletion(t, o, nil, ":4", "chat", "path", "claude:"+claudeID, "")
	// --cli completes every CLI name, locator or not.
	checkCompletion(t, o, []string{"agy", "claude", "codex", "copilot", "kimi", "opencode", "pi"}, ":4", "chat", "ls", "--cli", "")
}

func TestComplete_Switch(t *testing.T) {
	home := t.TempDir()
	state := filepath.Join(home, "state")
	o := chatOpts(t, home, "XDG_STATE_HOME="+state)

	// Exportable <cli>: prefixes (gemini has no export reader so it is excluded),
	// plus stored export IDs, with no-space + default file completion (:2).
	setupRichClaudeChat(t, home, claudeID, home, "ok")
	expR := runEnv(t, o, "chat", "export", "claude:"+claudeID, "--json")
	if expR.exit != 0 {
		t.Fatal(expR.stderr)
	}
	var expEnv exportEnvelope
	_ = json.Unmarshal([]byte(expR.stdout), &expEnv)

	wantSources := []string{"agy:", "claude:", "codex:", "copilot:", "kimi:", "opencode:", "pi:", expEnv.Result.ID}
	checkCompletion(t, o, wantSources, ":2", "switch", "")
	checkCompletion(t, o, []string{"claude:", "codex:", "copilot:"}, ":2", "switch", "c")
	checkCompletion(t, o, []string{expEnv.Result.ID}, ":0", "switch", "26")
	checkCompletion(t, o, nil, ":4", "switch", "claude:"+claudeID, "")

	// Flag completions.
	checkCompletion(t, o, []string{"antigravity", "claude", "claude-codex-kimi", "codex", "opencode-muse", "pi-gemini"}, ":4", "switch", "--preset", "")
	checkCompletion(t, o, []string{"antigravity", "claude", "claude-codex-kimi", "codex", "opencode-muse", "pi-gemini"}, ":4", "switch", "-p", "")
	checkCompletion(t, o, shippedRoleNames, ":4", "switch", "--role", "")
	checkCompletion(t, o, []string{"agy", "claude", "codex", "copilot", "kimi", "opencode", "pi"}, ":4", "switch", "--cli", "")
	checkCompletion(t, o, []string{"auto", "canonical", "native", "prompt"}, ":4", "switch", "--mode", "")
	checkCompletion(t, o, []string{"low", "medium", "high", "xhigh"}, ":4", "switch", "-c", "codex", "-e", "")
	checkCompletion(t, o, []string{"gpt-5.6-luna", "gpt-5.6-sol", "gpt-6.3-astra"}, ":4", "switch", "-c", "codex", "-m", "")

	// After --: agent args use default file completion (:0).
	checkCompletion(t, o, nil, ":0", "switch", "claude:"+claudeID, "--", "")
	checkCompletion(t, o, nil, ":0", "switch", "claude:"+claudeID, "--", "--cli", "")
}

func TestComplete_DoctorTakesNoArguments(t *testing.T) {
	checkCompletion(t, opts{env: []string{"PATH=" + t.TempDir()}}, nil, ":4", "doctor", "")
}

func checkRootCompletion(t *testing.T, o opts, roles []string) {
	t.Helper()
	lines, directive, r := completion(t, o, "__complete", "")
	if directive != ":4" || r.exit != 0 {
		t.Errorf("root completion: directive %q, exit %d, stderr %q", directive, r.exit, r.stderr)
	}
	checkCompletionStderr(t, r)
	var commands, bareNames []string
	for _, line := range lines {
		name, _, described := strings.Cut(line, "\t")
		if described {
			if len(bareNames) != 0 {
				t.Errorf("command %q appeared after roles", name)
			}
			commands = append(commands, name)
		} else {
			bareNames = append(bareNames, name)
		}
	}
	if !slices.Equal(commands, completionRootCommands) || !slices.Equal(bareNames, roles) {
		t.Errorf("root completion: commands %q, roles %q, want %q then %q", commands, bareNames, completionRootCommands, roles)
	}
}

func TestComplete_Positions(t *testing.T) {
	hook := newHookFixture(t)
	discovery := newModelsEnv(t)
	o := hook.opts("XDG_STATE_HOME="+discovery.state, "PATH="+discovery.tools)
	o.dir = filepath.Join(gitRepo(t), "nested")
	mkdir(t, o.dir)
	writeFile(t, filepath.Join(filepath.Dir(o.dir), "gig.yaml"), "presets: {repo-one: {extends: codex}}\n")
	writePreset(t, o.home, "mine", "extends: codex\n")
	writePreset(t, o.home, "unusable", "extends: missing\n")
	writeRoles(t, o.home, "test", "roles: {triage: {}, models: {}}\n")
	writeCLI(t, o.home, "mycli", "start: [mycli]\nroles: {worker: {model: opus}}\ncan: {effort: [tiny, medium]}\n")
	hook.answering("hexo", `{"preset":"mine"}`)
	hook.answering("first", `{}`)

	cache := writeFile(t, discovery.cacheFile("codex"), oldCodexCache)
	configRoot := filepath.Join(o.home, ".config", "gig")
	configBefore := snapshotFiles(t, configRoot)
	stateBefore := snapshotFiles(t, discovery.state)

	checkRootCompletion(t, o, append(append(slices.Clone(shippedRoleNames), "triage"), "quick", "research", "think"))
	roles := append(slices.Clone(shippedRoleNames), "models", "triage")
	allPresets := []string{"antigravity", "claude", "claude-codex-kimi", "codex", "mine", "opencode-muse", "pi-gemini", "repo-one"}
	userPresets := []string{"mine"}
	clis := []string{"agy", "claude", "codex", "copilot", "kimi", "mycli", "opencode", "pi"}
	fields := []string{"description", "extends"}
	for _, role := range roles {
		fields = append(fields, role+".cli", role+".model", role+".effort")
	}

	for _, command := range []string{"who", "start", "run"} {
		t.Run(command, func(t *testing.T) {
			checkCompletion(t, o, roles, ":4", command, "")
			for _, flag := range []string{"--preset", "-p"} {
				checkCompletion(t, o, allPresets, ":4", command, flag, "")
			}
			for _, flag := range []string{"--cli", "-c"} {
				checkCompletion(t, o, clis, ":4", command, flag, "")
			}
			checkCompletion(t, o, clis, ":4", command, "--cli=")
			checkCompletion(t, o, []string{"codex", "copilot"}, ":4", command, "--cli=co")
		})
	}

	for _, tc := range []struct {
		args []string
		want []string
	}{
		{[]string{"who", "--all", ""}, nil},
		{[]string{"who", "--cli", "codex", "--model", ""}, []string{"fake-codex", "gpt-5.6-luna", "gpt-5.6-sol", "gpt-6.3-astra"}},
		{[]string{"who", "--cli", "codex", "--effort", ""}, []string{"low", "medium", "high", "xhigh"}},
		{[]string{"start", "-c=codex", "fast", "-e", ""}, []string{"low", "medium", "high", "xhigh"}},
		{[]string{"run", "-e", ""}, []string{"low", "medium", "high", "xhigh", "max", "none", "minimal", "tiny", "off"}},
		{[]string{"who", "--cli=kimi", "--effort", ""}, nil},
		{[]string{"who", "--cli", "nope", "--effort", ""}, nil},
		{[]string{"who", "--cli=mycli", "--effort", ""}, []string{"tiny", "medium"}},
		{[]string{"clis", "show", ""}, clis},
		{[]string{"models", ""}, clis},
		{[]string{"preset", "show", ""}, allPresets},
		{[]string{"preset", "use", ""}, allPresets},
		{[]string{"preset", "cp", ""}, allPresets},
		{[]string{"preset", "set", ""}, userPresets},
		{[]string{"preset", "unset", ""}, userPresets},
		{[]string{"preset", "mv", ""}, userPresets},
		{[]string{"preset", "rm", ""}, userPresets},
		{[]string{"preset", "set", "mine", ""}, fields},
		{[]string{"preset", "unset", "mine", ""}, fields},
		{[]string{"context", "rm", ""}, []string{"first", "hexo"}},
		{[]string{"hook", "rm", ""}, []string{"first", "hexo"}},
		{[]string{"hooks", "ls", "cl"}, []string{"claude"}},
		{[]string{"events", "ls", "cl"}, []string{"claude"}},
		{[]string{"role", "rm", ""}, []string{"models", "triage"}},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			checkCompletion(t, o, tc.want, ":4", tc.args...)
		})
	}
	if hook.ran("first") || hook.ran("hexo") {
		t.Error("completion ran a registered hook")
	}
	if got := discovery.runs("codex"); got != 0 {
		t.Errorf("completion ran discovery %d times", got)
	}
	if !maps.Equal(configBefore, snapshotFiles(t, configRoot)) {
		t.Error("completion changed the config root")
	}
	if !maps.Equal(stateBefore, snapshotFiles(t, discovery.state)) {
		t.Errorf("completion changed the state directory containing %s", cache)
	}
}

const oldCodexCache = `{"schema":1,"cli":"codex","fetched_at":"2020-01-01T00:00:00Z","discover":{"reader":"codex"},"default":"","models":[{"id":"fake-codex","source":"tool"}]}`

func TestComplete_Models(t *testing.T) {
	m := newModelsEnv(t)
	o := m.opts("PATH=" + m.tools)
	definition := []string{"gpt-5.6-luna", "gpt-5.6-sol", "gpt-6.3-astra"}
	cached := append([]string{"fake-codex"}, definition...)
	checkCompletion(t, o, definition, ":4", "who", "--cli", "codex", "--model", "")
	if exists(m.cacheFile("codex")) {
		t.Error("completion created the missing cache entry")
	}

	writeFile(t, m.cacheFile("codex"), oldCodexCache)
	checkCompletion(t, o, cached, ":4", "who", "-c", "codex", "-m", "")
	checkCompletion(t, o, cached, ":4", "start", "fast", "--cli=codex", "--model=")
	checkCompletion(t, o, cached, ":4", "run", "-ccodex", "-m", "")
	checkCompletion(t, o, nil, ":4", "who", "--cli", "nope", "--model", "")

	writeCLI(t, m.home, "mycli", "start: [mycli]\nroles: {worker: {model: opus}, fast: {model: openrouter/moonshotai/kimi-k3.1-pro}}\n")
	allModels := append([]string{"gemini-3.8-flash", "gemini-4-carbon", "opus", "sonnet"}, cached...)
	allModels = append(allModels, "openrouter/moonshotai/kimi-k3.1-pro")
	checkCompletion(t, o, allModels, ":4", "who", "--model", "")
	checkCompletion(t, o, []string{"openrouter/moonshotai/kimi-k3.1-pro"}, ":4", "who", "--model", "openrouter/moon")
	if got := readFile(t, m.cacheFile("codex")); got != oldCodexCache {
		t.Errorf("completion changed the stale cache to %q", got)
	}

	writeFile(t, m.cacheFile("codex"), "corrupt JSON")
	checkCompletion(t, o, definition, ":4", "who", "--cli", "codex", "--model", "")
	if got := readFile(t, m.cacheFile("codex")); got != "corrupt JSON" {
		t.Errorf("completion changed the corrupt cache to %q", got)
	}
	if got := m.runs("codex"); got != 0 {
		t.Errorf("completion ran discovery %d times", got)
	}
}

func TestComplete_PrefixesAndWarnings(t *testing.T) {
	m := newModelsEnv(t)
	o := m.opts("PATH=" + m.tools)
	checkCompletion(t, o, []string{"review"}, ":4", "who", "re")
	checkCompletion(t, o, []string{"claude", "claude-codex-kimi"}, ":4", "who", "--preset", "cl")
	writeRoles(t, o.home, "test", "roles: {reviews: {}}\n")
	checkCompletion(t, o, []string{"review", "reviews"}, ":4", "who", "re")
	writePreset(t, o.home, "mine", "extends: codex\n")
	writePreset(t, o.home, "broken", "roles: [\n")
	checkCompletion(t, o, []string{"mine"}, ":4", "preset", "show", "m")
	checkCompletion(t, o, []string{"review.model"}, ":4", "preset", "set", "mine", "review.mo")
}

func TestComplete_WithoutHome(t *testing.T) {
	o := opts{noHome: true, env: []string{"XDG_STATE_HOME=" + t.TempDir(), "PATH=" + t.TempDir()}}
	checkRootCompletion(t, o, nil)
	checkCompletion(t, o, nil, ":4", "who", "")
	checkCompletion(t, o, nil, ":4", "who", "--preset", "")
	checkCompletion(t, o, nil, ":4", "preset", "show", "")
	checkCompletion(t, o, nil, ":4", "review", "-c", "")
}

func TestComplete_OtherPositions(t *testing.T) {
	m := newModelsEnv(t)
	o := m.opts("PATH=" + m.tools)
	for _, args := range [][]string{
		{"who", "review", ""},
		{"start", "worker", ""},
		{"run", "fast", ""},
		{"clis", "show", "codex", ""},
		{"models", "codex", ""},
		{"preset", "show", "codex", ""},
		{"preset", "use", "codex", ""},
		{"preset", "cp", "claude", ""},
		{"preset", "set", "mine", "worker.cli", ""},
		{"preset", "unset", "mine", "worker.cli", ""},
		{"preset", "mv", "mine", ""},
		{"preset", "rm", "mine", ""},
		{"hook", "rm", "hexo", ""},
		{"role", "rm", "triage", ""},
		{"bogus", ""},
	} {
		checkCompletion(t, o, nil, ":4", args...)
	}
	for _, command := range []string{"start", "run"} {
		checkCompletion(t, o, nil, ":0", command, "worker", "--", "")
		checkCompletion(t, o, nil, ":0", command, "worker", "--", "--cli", "")
	}
}

func TestComplete_RoleShorthand(t *testing.T) {
	m := newModelsEnv(t)
	o := m.opts("PATH=" + m.tools)
	clis := []string{"agy", "claude", "codex", "copilot", "kimi", "opencode", "pi"}
	checkCompletion(t, o, clis, ":4", "review", "-c", "")
	checkCompletion(t, o, nil, ":4", "review", "")
	checkCompletion(t, o, []string{"review"}, ":4", "rev")
	checkCompletion(t, o, []string{"review"}, ":4", "review")
	checkCompletion(t, o, nil, ":4", "sesion", "-c", "")
	checkCompletion(t, o, []string{"gpt-5.6-luna", "gpt-5.6-sol", "gpt-6.3-astra"}, ":4", "--cli=codex", "review", "--model", "")
	checkCompletionRequest(t, o, "__completeNoDesc", clis, ":4", "review", "-c", "")
	checkCompletionRequest(t, o, "__completeNoDesc", []string{"--approval", "--cli", "--effort", "--fork", "--help", "--json", "--model", "--preset", "--resume"}, ":4", "review", "--")
	writeRoles(t, m.home, "test", "roles: {models: {}, triage: {}}\n")
	checkCompletion(t, o, clis, ":4", "models", "")
	checkCompletion(t, o, clis, ":4", "triage", "-c", "")
}

func TestComplete_AlreadyTypedOverrides(t *testing.T) {
	m := newModelsEnv(t)
	o := m.opts("PATH=" + m.tools)
	for _, tc := range []struct {
		args []string
		want []string
	}{
		{[]string{"start", "-pclaude", ""}, shippedRoleNames},
		{[]string{"who", "-ccodex", "re"}, []string{"review"}},
		{[]string{"who", "-c=codex", "re"}, []string{"review"}},
		{[]string{"who", "-mopus", "re"}, []string{"review"}},
		{[]string{"who", "-ehigh", "re"}, []string{"review"}},
		{[]string{"run", "fast", "-ccodex", ""}, nil},
		{[]string{"-c", "codex", "re"}, []string{"review", "research"}},
		{[]string{"-ccodex", "re"}, []string{"review", "research"}},
		{[]string{"--cli=codex", "re"}, []string{"review", "research"}},
		{[]string{"--json", "re"}, []string{"review", "research"}},
		{[]string{"-c", "re"}, nil},
		{[]string{"who", "--model", "-p", "re"}, []string{"review"}},
	} {
		checkCompletion(t, o, tc.want, ":4", tc.args...)
	}
	checkCompletion(t, o, nil, ":0", "run", "fast", "--", "-ccodex", "-m", "-p")
	checkCompletion(t, o, nil, ":4", "-v", "-")
	checkCompletionRequest(t, o, "__completeNoDesc",
		[]string{"--all", "--approval", "--cli", "-c", "--effort", "-e", "--fork", "--help", "-h", "--json", "--model", "-m", "--preset", "-p", "--resume"},
		":4", "who", "-")
}

func TestComplete_EmptyShortCLI(t *testing.T) {
	m := newModelsEnv(t)
	o := m.opts("PATH=" + m.tools)
	for _, tc := range []struct {
		flag string
		want []string
	}{
		{"-m", []string{"gemini-3.8-flash", "gemini-4-carbon", "opus", "sonnet", "gpt-5.6-luna", "gpt-5.6-sol", "gpt-6.3-astra"}},
		{"-e", []string{"low", "medium", "high", "xhigh", "max", "none", "minimal", "off"}},
	} {
		checkCompletion(t, o, tc.want, ":4", "who", "--cli=", tc.flag, "")
		checkCompletion(t, o, tc.want, ":4", "who", "-c=", tc.flag, "")
	}
}

func TestComplete_DashPrefixedOverrideValue(t *testing.T) {
	m := newModelsEnv(t)
	o := m.opts("PATH=" + m.tools)
	writeCLI(t, m.home, "local", "start: [local]\nroles: {worker: {model: '-preview'}}\n")
	want := []string{"-preview"}
	checkCompletion(t, o, want, ":4", "who", "--cli", "local", "--model=-p")
	checkCompletion(t, o, want, ":4", "who", "--cli", "local", "--model", "-p")
	checkCompletion(t, o, want, ":4", "who", "-c", "local", "-m", "-p")
	checkCompletionRequest(t, o, "__completeNoDesc", want, ":4", "who", "-clocal", "-m", "-")
}

func TestComplete_ReservedShorthandRole(t *testing.T) {
	m := newModelsEnv(t)
	o := m.opts("PATH=" + m.tools)
	writeRoles(t, m.home, "test", "roles: {models: {}}\n")

	checkCompletion(t, o, nil, ":4", "-c", "codex", "mod")
	for _, command := range []string{"start", "who", "run"} {
		checkCompletion(t, o, []string{"models"}, ":4", command, "-c", "codex", "mod")
	}
}

func TestComplete_LiteralSeparator(t *testing.T) {
	m := newModelsEnv(t)
	o := m.opts("PATH=" + m.tools)
	for _, args := range [][]string{
		{"--", "re"},
		{"--", "mo"},
		{"--", "-"},
		{"-c", "codex", "--", "re"},
		{"who", "--", "--model", ""},
		{"who", "--", "review", ""},
		{"who", "--", "--cli=re"},
		{"who", "review", "--", "re"},
	} {
		checkCompletion(t, o, nil, ":4", args...)
	}
	checkCompletion(t, o, []string{"review"}, ":4", "who", "--", "re")
	checkCompletion(t, o, []string{"review"}, ":4", "who", "--model", "--", "re")
	for _, command := range []string{"start", "run", "review"} {
		checkCompletion(t, o, nil, ":0", command, "--", "--cli=re")
	}
}

func TestComplete_SkipsCandidateDelimiters(t *testing.T) {
	m := newModelsEnv(t)
	o := m.opts("PATH=" + m.tools)
	writeCLI(t, m.home, "local", `start: [local]
roles:
  session: {model: "m-tab\tdescription"}
  worker: {model: "m-lf\nextra"}
  fast: {model: "m-cr\rextra"}
  review: {model: ordinary-model}
can: {effort: ["e-tab\tdescription", low, "e-lf\nextra", "e-cr\rextra", high]}
discover: {reader: codex}
`)
	writeFile(t, m.cacheFile("local"), `{"schema":1,"cli":"local","fetched_at":"2020-01-01T00:00:00Z","discover":{"reader":"codex"},"models":[{"id":"cached-model","source":"tool"},{"id":"cached-tab\tdescription","source":"tool"}]}`)

	for _, request := range []string{"__complete", "__completeNoDesc"} {
		checkCompletionRequest(t, o, request, []string{"cached-model", "ordinary-model"}, ":4", "who", "--cli", "local", "--model", "")
		checkCompletionRequest(t, o, request, []string{"low", "high"}, ":4", "who", "--cli", "local", "--effort", "")
	}
}

func TestComplete_SkipsTrimmedAndEmptyCandidates(t *testing.T) {
	m := newModelsEnv(t)
	o := m.opts("PATH=" + m.tools)
	writeCLI(t, m.home, "local", `start: [local]
roles:
  session: {model: " padded "}
  worker: {model: ordinary-model}
can: {effort: [" normal", "", "trailing ", "wide\u2003", high]}
`)

	for _, request := range []string{"__complete", "__completeNoDesc"} {
		checkCompletionRequest(t, o, request, []string{"ordinary-model"}, ":4", "who", "--cli", "local", "--model", "")
		checkCompletionRequest(t, o, request, nil, ":4", "who", "--cli", "local", "--model", " p")
		checkCompletionRequest(t, o, request, []string{"high"}, ":4", "who", "--cli", "local", "--effort", "")
	}
}

// A name with whitespace inside is split by the generated Bash script
// (compgen -W), so accepting it would insert a different string.
func TestComplete_SkipsCandidatesWithInnerWhitespace(t *testing.T) {
	m := newModelsEnv(t)
	o := m.opts("PATH=" + m.tools)
	writeCLI(t, m.home, "local", `start: [local]
roles:
  session: {model: "model alpha"}
  worker: {model: ordinary-model}
  fast: {model: "wide\u2003gap"}
can: {effort: ["normal speed", high, "no\u00a0break"]}
discover: {reader: codex}
`)
	writeFile(t, m.cacheFile("local"), `{"schema":1,"cli":"local","fetched_at":"2020-01-01T00:00:00Z","discover":{"reader":"codex"},"models":[{"id":"cached-model","source":"tool"},{"id":"cached model","source":"tool"}]}`)

	for _, request := range []string{"__complete", "__completeNoDesc"} {
		checkCompletionRequest(t, o, request, []string{"cached-model", "ordinary-model"}, ":4", "who", "--cli", "local", "--model", "")
		checkCompletionRequest(t, o, request, nil, ":4", "who", "--cli", "local", "--model", "mo")
		checkCompletionRequest(t, o, request, []string{"high"}, ":4", "who", "--cli", "local", "--effort", "")
	}
}

// The generated Bash script hands candidates to compgen -W, which expands
// them (parameters, command substitution, braces, tilde, quoting). Only
// names made of safe characters may reach it.
func TestComplete_OffersOnlyShellSafeNames(t *testing.T) {
	m := newModelsEnv(t)
	o := m.opts("PATH=" + m.tools)
	writeCLI(t, m.home, "local", `start: [local]
roles:
  session: {model: 'def$(id)'}
  worker: {model: ordinary-model}
can: {effort: ['e$(id)', high, 'x{a,b}', "e'q", x-high]}
discover: {reader: codex}
`)
	writeFile(t, m.cacheFile("local"), `{"schema": 1, "cli": "local", "fetched_at": "2020-01-01T00:00:00Z", "discover": {"reader": "codex"}, "models": [{"id": "m$(id)", "source": "tool"}, {"id": "m`+"`"+`id`+"`"+`", "source": "tool"}, {"id": "m$HOME", "source": "tool"}, {"id": "m${HOME}", "source": "tool"}, {"id": "m{a,b}", "source": "tool"}, {"id": "~m", "source": "tool"}, {"id": "m'q", "source": "tool"}, {"id": "m\"q", "source": "tool"}, {"id": "m\\q", "source": "tool"}, {"id": "m;x", "source": "tool"}, {"id": "m|x", "source": "tool"}, {"id": "m&x", "source": "tool"}, {"id": "m*", "source": "tool"}, {"id": "m?", "source": "tool"}, {"id": "m<x", "source": "tool"}, {"id": "m>x", "source": "tool"}, {"id": "m!x", "source": "tool"}, {"id": "m#x", "source": "tool"}, {"id": "m(x)", "source": "tool"}, {"id": "m%x", "source": "tool"}, {"id": "mé", "source": "tool"}, {"id": "a:b@c+d=e,f_g", "source": "tool"}, {"id": "claude-opus-4-7[1m]", "source": "tool"}, {"id": "openrouter/moonshotai/kimi-k3.1-pro", "source": "tool"}]}`)

	wantModels := []string{"a:b@c+d=e,f_g", "claude-opus-4-7[1m]", "openrouter/moonshotai/kimi-k3.1-pro", "ordinary-model"}
	for _, request := range []string{"__complete", "__completeNoDesc"} {
		checkCompletionRequest(t, o, request, wantModels, ":4", "who", "--cli", "local", "--model", "")
		checkCompletionRequest(t, o, request, nil, ":4", "who", "--cli", "local", "--model", "m")
		checkCompletionRequest(t, o, request, nil, ":4", "who", "--cli", "local", "--model", "def")
		checkCompletionRequest(t, o, request, []string{"high", "x-high"}, ":4", "who", "--cli", "local", "--effort", "")
	}
}

func TestComplete_PresetUseClear(t *testing.T) {
	m := newModelsEnv(t)
	o := m.opts("PATH=" + m.tools)
	checkCompletion(t, o, nil, ":4", "preset", "use", "--clear", "co")
	checkCompletion(t, o, []string{"codex"}, ":4", "preset", "use", "co")
	checkCompletion(t, o, []string{"codex"}, ":4", "preset", "use", "--clear=false", "co")
}

// R12: the root offers effective aliases; the who/start/run role completion
// offers roles only.
func TestComplete_AliasesOnlyAtTheRoot(t *testing.T) {
	o := opts{home: t.TempDir(), env: []string{"PATH=" + t.TempDir()}}
	checkRootCompletion(t, o, append(slices.Clone(shippedRoleNames), "quick", "research", "think"))
	checkCompletion(t, o, []string{"quick"}, ":4", "qui")
	for _, command := range []string{"who", "start", "run"} {
		checkCompletion(t, o, nil, ":4", command, "qui")
	}
	// A disabled alias is no longer offered at the root.
	writeAliases(t, o.home, "aliases:\n  think: null\n")
	checkRootCompletion(t, o, append(slices.Clone(shippedRoleNames), "quick", "research"))
}
