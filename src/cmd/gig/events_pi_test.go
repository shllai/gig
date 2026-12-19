package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// piExtensionFile is where gig writes pi's extension, under the rig's HOME.
func piExtensionFile(home, tool string) string {
	return filepath.Join(home, ".pi", "agent", "extensions", "gig-"+tool+".js")
}

func TestEventsPi_LsReportsTheInstallerAndMoments(t *testing.T) {
	f, o := eventsRig(t, "pi")
	rows := eventsRows(t, runEnv(t, o, "events", "ls", "pi", "--json"))
	if len(rows) != 1 || rows[0]["cli"] != "pi" || rows[0]["installer"] != "pi-extension" {
		t.Fatalf("ls rows = %v", rows)
	}
	if want := filepath.Join(f.home, ".pi", "agent", "extensions"); rows[0]["path"] != want {
		t.Errorf("path = %v, want %v", rows[0]["path"], want)
	}
	var moments []string
	for _, m := range rows[0]["moments"].([]any) {
		moments = append(moments, m.(string))
	}
	if want := []string{"session_start", "turn_start", "tool_start", "tool_end", "waiting", "idle", "session_end", "compact"}; !reflect.DeepEqual(moments, want) {
		t.Errorf("moments = %v, want %v", moments, want)
	}
}

// The native event each moment maps to, as `gig clis show` reports the facts.
func TestEventsPi_MomentMap(t *testing.T) {
	var events struct {
		Installer struct{ Reader string } `json:"installer"`
		Path      string                  `json:"path"`
		Moments   map[string][]struct {
			Event   string `json:"event"`
			Matcher string `json:"matcher"`
		} `json:"moments"`
		Payload struct {
			ChatField string `json:"chat_field"`
		} `json:"payload"`
		Note string `json:"note"`
	}
	raw := clisShowJSON(t, opts{}, "pi")["events"]
	if err := json.Unmarshal(raw, &events); err != nil {
		t.Fatalf("events: %v\n%s", err, raw)
	}
	want := map[string][]string{
		"session_start": {"session_start"}, "turn_start": {"agent_start"},
		"tool_start": {"tool_execution_start"}, "tool_end": {"tool_execution_end"},
		"waiting": {"ui_prompt_start"}, "idle": {"agent_settled"}, "session_end": {"session_shutdown"},
		"compact": {"session_before_compact", "session_compact"},
	}
	got := map[string][]string{}
	for moment, hooks := range events.Moments {
		for _, h := range hooks {
			if h.Matcher != "" {
				t.Errorf("%s: unexpected matcher %+v", moment, h)
			}
			got[moment] = append(got[moment], h.Event)
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("moments = %v, want %v", got, want)
	}
	if events.Installer.Reader != "pi-extension" || events.Payload.ChatField != "session_id" ||
		events.Path != "${PI_CODING_AGENT_DIR:-~/.pi/agent}/extensions" || !strings.Contains(events.Note, "/reload") {
		t.Errorf("events = %+v", events)
	}
}

func TestEventsPi_ExtensionShape(t *testing.T) {
	f, o := eventsRig(t, "pi")
	if r := runEnv(t, o, installArgs("--cli", "pi")...); r.exit != 0 {
		t.Fatalf("exit %d: %s", r.exit, r.stderr)
	}
	path := piExtensionFile(f.home, "hexokit")
	body := readFile(t, path)
	if first := strings.SplitN(body, "\n", 2)[0]; first != "// managed-by: gig events --by hexokit — do not edit" {
		t.Errorf("first line = %q", first)
	}
	for _, want := range []string{
		"export default function", "pi.on(", "ctx.sessionManager.getSessionId()", "node:child_process",
		`"session_start"`, `"agent_start"`, `"tool_execution_start"`, `"tool_execution_end"`,
		`"ui_prompt_start"`, `"agent_settled"`, `"session_shutdown"`, `"session_id"`,
		`["/bin/sh", "-c", "true", "pi", "turn_start"]`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("extension lacks %q:\n%s", want, body)
		}
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o644 {
		t.Errorf("extension mode = %v (%v), want 0644", info.Mode().Perm(), err)
	}
	if s := runEnv(t, o, "events", "status"); s.exit != 0 {
		t.Errorf("status exit %d, want current: %s%s", s.exit, s.stdout, s.stderr)
	}
	// A second identical install changes nothing.
	r := runEnv(t, o, installArgs("--cli", "pi", "--json")...)
	if r.exit != 0 {
		t.Fatal(r.stderr)
	}
	if got := eventsJSON(t, r)["clis"].([]any)[0].(map[string]any)["action"]; got != "unchanged" {
		t.Errorf("reinstall action = %v, want unchanged", got)
	}
	if r := runEnv(t, o, "events", "rm", "--by", "hexokit", "--cli", "pi"); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("rm did not delete the extension: %v", err)
	}
}

func TestEventsPi_AgentDirMovesTheExtensionsDirectory(t *testing.T) {
	f, o := eventsRig(t, "pi")
	agent := t.TempDir()
	o.env = append(o.env, "PI_CODING_AGENT_DIR="+agent)
	if r := runEnv(t, o, installArgs("--cli", "pi")...); r.exit != 0 {
		t.Fatalf("exit %d: %s", r.exit, r.stderr)
	}
	if _, err := os.Stat(filepath.Join(agent, "extensions", "gig-hexokit.js")); err != nil {
		t.Errorf("no extension under PI_CODING_AGENT_DIR: %v", err)
	}
	if _, err := os.Stat(piExtensionFile(f.home, "hexokit")); !os.IsNotExist(err) {
		t.Error("the default directory was written despite PI_CODING_AGENT_DIR")
	}
}

func TestEventsPi_DryRunWritesNothing(t *testing.T) {
	f, o := eventsRig(t, "pi")
	if r := runEnv(t, o, installArgs("--cli", "pi", "--dry-run")...); r.exit != 0 {
		t.Fatalf("exit %d: %s", r.exit, r.stderr)
	}
	if _, err := os.Stat(filepath.Join(f.home, ".pi")); !os.IsNotExist(err) {
		t.Error("a dry run created pi's directories")
	}
}

func TestEventsPi_RefusesAFileWithoutTheMark(t *testing.T) {
	f, o := eventsRig(t, "pi")
	path := piExtensionFile(f.home, "hexokit")
	const mine = "export default function () {} // a person's own extension\n"
	writeFile(t, path, mine)
	for name, args := range map[string][]string{
		"install": installArgs("--cli", "pi"),
		"rm":      {"events", "rm", "--by", "hexokit", "--cli", "pi"},
	} {
		if r := runEnv(t, o, args...); r.exit != 1 {
			t.Errorf("%s over an unmarked file: exit %d, want 1 (%s)", name, r.exit, r.stderr)
		}
		if got := readFile(t, path); got != mine {
			t.Errorf("%s changed an unmarked file:\n%s", name, got)
		}
	}
	// A mark for another tool is not this tool's mark.
	other := "// managed-by: gig events --by someoneelse — do not edit\n" + mine
	writeFile(t, path, other)
	if r := runEnv(t, o, installArgs("--cli", "pi")...); r.exit != 1 {
		t.Errorf("install over another tool's mark: exit %d, want 1", r.exit)
	}
	if got := readFile(t, path); got != other {
		t.Error("install changed another tool's file")
	}
}

func TestEventsPi_TwoToolsKeepTwoFiles(t *testing.T) {
	f, o := eventsRig(t, "pi")
	for _, tool := range []string{"hexokit", "fab"} {
		if r := runEnv(t, o, "events", "install", "--by", tool, "--cli", "pi", "--", "/bin/true", "{moment}"); r.exit != 0 {
			t.Fatalf("%s: %s", tool, r.stderr)
		}
	}
	if r := runEnv(t, o, "events", "rm", "--by", "fab", "--cli", "pi"); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	if _, err := os.Stat(piExtensionFile(f.home, "hexokit")); err != nil {
		t.Errorf("rm --by fab removed hexokit's extension: %v", err)
	}
	if _, err := os.Stat(piExtensionFile(f.home, "fab")); !os.IsNotExist(err) {
		t.Error("rm --by fab left fab's extension")
	}
}

// piFakeAPI is the slice of pi's extension API the generated file uses: a
// factory receives `pi`, subscribes with pi.on, and each handler receives
// (event, ctx) where ctx.sessionManager.getSessionId() names the session.
const piFakeAPI = `
const handlers = {};
const pi = { on(name, fn) { (handlers[name] ||= []).push(fn); } };
let sessionId = "sess-1";
const ctx = { sessionManager: { getSessionId() { return sessionId; } } };
async function fire(name, event) {
  for (const fn of handlers[name] || []) await fn(event || {}, ctx);
}
`

// runNodePiExtension installs the extension, copies it to an .mjs and drives it
// under plain node with the fake pi API. Every moment's command records its argv
// and stdin under rec/<moment>/.
func runNodePiExtension(t *testing.T, harness string) (rec string) {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	f, o := eventsRig(t, "pi")
	dir := t.TempDir()
	rec = filepath.Join(dir, "rec")
	mkdir(t, rec)
	script := filepath.Join(dir, "hook")
	const hook = `#!/bin/sh
out="$1/$2"; mkdir -p "$out"
shift; shift
: > "$out/argv"
for a in "$@"; do printf '%s\n' "$a" >> "$out/argv"; done
cat > "$out/stdin"
`
	if err := os.WriteFile(script, []byte(hook), 0o755); err != nil {
		t.Fatal(err)
	}
	if r := runEnv(t, o, "events", "install", "--by", "hexokit", "--cli", "pi", "--", script, rec, "{moment}", "{cli}"); r.exit != 0 {
		t.Fatalf("install: %s", r.stderr)
	}
	mjs := filepath.Join(dir, "gig-hexokit.mjs")
	if err := os.WriteFile(mjs, []byte(readFile(t, piExtensionFile(f.home, "hexokit"))), 0o644); err != nil {
		t.Fatal(err)
	}
	h := strings.ReplaceAll(`import factory from "file://EXT";`+piFakeAPI+`
await factory(pi);
`+harness+`
await new Promise((r) => setTimeout(r, 800));
`, "EXT", mjs)
	hpath := filepath.Join(dir, "harness.mjs")
	if err := os.WriteFile(hpath, []byte(h), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(node, hpath)
	cmd.Env = []string{"HOME=" + dir, "PATH=/usr/bin:/bin"}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("node harness: %v\n%s", err, out)
	}
	return rec
}

func TestEventsPi_NodeEveryMomentFires(t *testing.T) {
	rec := runNodePiExtension(t, `
await fire("session_start", { reason: "startup" });
await fire("agent_start");
await fire("tool_execution_start", { toolName: "bash" });
await fire("tool_execution_end", { toolName: "bash", isError: false });
await fire("ui_prompt_start", { kind: "confirm" });
await fire("agent_settled");
await fire("session_shutdown", { reason: "quit" });
`)
	for _, moment := range []string{"session_start", "turn_start", "tool_start", "tool_end", "waiting", "idle", "session_end"} {
		argv, err := os.ReadFile(filepath.Join(rec, moment, "argv"))
		if err != nil {
			t.Errorf("%s: the extension never ran the command: %v", moment, err)
			continue
		}
		if got := strings.Fields(string(argv)); !reflect.DeepEqual(got, []string{"pi"}) {
			t.Errorf("%s: argv = %q, want the {cli} argument only", moment, argv)
		}
		stdin, _ := os.ReadFile(filepath.Join(rec, moment, "stdin"))
		if strings.TrimSpace(string(stdin)) != `{"session_id":"sess-1"}` {
			t.Errorf("%s: stdin = %q, want the session id payload", moment, stdin)
		}
	}
}

func TestEventsPi_NodeNoSessionIdDoesNothingAndErrorsAreSwallowed(t *testing.T) {
	rec := runNodePiExtension(t, `
sessionId = undefined;
await fire("agent_start");
sessionId = "";
await fire("agent_settled");
// A session manager that throws must not break the agent.
ctx.sessionManager.getSessionId = () => { throw new Error("boom"); };
await fire("session_start");
`)
	entries, _ := os.ReadDir(rec)
	if len(entries) != 0 {
		t.Errorf("a handler with no session id ran a command: %v", entries)
	}
}
