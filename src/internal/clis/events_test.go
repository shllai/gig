package clis

import (
	"reflect"
	"strings"
	"testing"
)

func TestShippedDefinitionsAllCarryValidEvents(t *testing.T) {
	s, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"claude": InstallerNestedJSON, "codex": InstallerNestedJSON,
		"agy":     InstallerNamedJSON,
		"copilot": InstallerHookFile, "kimi": InstallerTOMLBlock,
		"opencode": InstallerOpenCodePlugin, "pi": InstallerPiExtension,
	}
	for name, installer := range want {
		def, err := s.Lookup(name)
		if err != nil {
			t.Fatal(err)
		}
		if def.Events == nil || def.Events.Installer == nil || def.Events.Installer.Reader != installer {
			t.Errorf("%s: events installer = %+v, want %s", name, def.Events, installer)
			continue
		}
		if def.Events.Path == "" || len(def.Events.Moments) == 0 {
			t.Errorf("%s: events needs a path and moments", name)
		}
		if len(def.SortedMoments()) == 0 {
			t.Errorf("%s: no sorted moments", name)
		}
	}
}

func TestEventsValidation(t *testing.T) {
	cases := []struct {
		name, body, wantErr string
	}{
		{"unknown moment", "events:\n  installer: {reader: nested-json}\n  path: ~/.x/settings.json\n  moments:\n    bogus: [{event: X}]\n", "bogus"},
		{"unknown installer", "events:\n  installer: {reader: nope}\n  path: ~/.x\n", "nope"},
		{"empty moment list", "events:\n  installer: {reader: nested-json}\n  path: ~/.x\n  moments:\n    idle: []\n", "idle"},
		{"empty event", "events:\n  installer: {reader: nested-json}\n  path: ~/.x\n  moments:\n    idle: [{matcher: m}]\n", "event"},
		{"bad path", "events:\n  installer: {reader: nested-json}\n  path: relative/path\n", "events.path"},
		{"unknown payload key", "events:\n  installer: {reader: nested-json}\n  path: ~/.x\n  moments:\n    idle: [{event: Stop}]\n  payload: {bogus: 1}\n", "bogus"},
		{"empty events", "events: {}\n", "at least one key"},
		{"bad disable_env with dollar", "events:\n  installer: {reader: nested-json}\n  path: ~/.x\n  disable_env: $GIG_HOOKS_DISABLED\n  moments:\n    idle: [{event: Stop}]\n", "events.disable_env"},
		{"bad disable_env starting digit", "events:\n  installer: {reader: nested-json}\n  path: ~/.x\n  disable_env: 1BAD\n  moments:\n    idle: [{event: Stop}]\n", "events.disable_env"},
		{"config_flag bad path", "events:\n  installer: {reader: nested-json}\n  path: ~/.x/hooks.json\n  config_flag: {path: relative/config.toml, section: features, key: codex_hooks}\n  moments:\n    idle: [{event: Stop}]\n", "events.config_flag.path"},
		{"config_flag empty section", "events:\n  installer: {reader: nested-json}\n  path: ~/.x/hooks.json\n  config_flag: {path: ~/.x/config.toml, section: '', key: codex_hooks}\n  moments:\n    idle: [{event: Stop}]\n", "events.config_flag.section"},
		{"config_flag bad section", "events:\n  installer: {reader: nested-json}\n  path: ~/.x/hooks.json\n  config_flag: {path: ~/.x/config.toml, section: 'a.b', key: codex_hooks}\n  moments:\n    idle: [{event: Stop}]\n", "events.config_flag.section"},
		{"config_flag empty key", "events:\n  installer: {reader: nested-json}\n  path: ~/.x/hooks.json\n  config_flag: {path: ~/.x/config.toml, section: features, key: ''}\n  moments:\n    idle: [{event: Stop}]\n", "events.config_flag.key"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			writeUser(t, root, "child", "extends: claude\nstart: [a]\n"+c.body)
			s, err := Load(root)
			if err != nil {
				t.Fatal(err)
			}
			var found bool
			for _, w := range s.Warnings {
				if strings.Contains(w, c.wantErr) {
					found = true
				}
			}
			if !found {
				t.Fatalf("warnings = %v, want one naming %q", s.Warnings, c.wantErr)
			}
			// The child is skipped, so it is not in the set.
			if _, err := s.Lookup("child"); err == nil {
				t.Error("skipped child should not resolve")
			}
		})
	}
}

func TestEventsExtendsMergesPerKeyAndMoment(t *testing.T) {
	root := t.TempDir()
	writeUser(t, root, "child", `extends: claude
start: [a]
events:
  moments:
    idle: [{event: ChildIdle}]
  payload:
    chat_field: thread_id
  note: child note
`)
	s, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	def, err := s.Lookup("child")
	if err != nil {
		t.Fatal(err)
	}
	if def.Events.Installer == nil || def.Events.Installer.Reader != InstallerNestedJSON {
		t.Errorf("installer not inherited: %+v", def.Events.Installer)
	}
	if def.Events.Path == "" {
		t.Error("path not inherited")
	}
	// The child's idle list replaces the parent's for that moment...
	if got := def.Events.Moments[MomentIdle]; len(got) != 1 || got[0].Event != "ChildIdle" {
		t.Errorf("idle = %+v, want the child's single ChildIdle", got)
	}
	// ...other moments are inherited.
	if len(def.Events.Moments[MomentTurnStart]) == 0 {
		t.Error("turn_start not inherited")
	}
	// payload merges per field.
	if def.Events.Payload.ChatField != "thread_id" || len(def.Events.Payload.MidTurnSources) == 0 {
		t.Errorf("payload = %+v, want chat_field merged and mid_turn_sources inherited", def.Events.Payload)
	}
	if def.Events.Note != "child note" {
		t.Errorf("note = %q", def.Events.Note)
	}
}

func TestFullCarriesEvents(t *testing.T) {
	s, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	def, _ := s.Lookup("claude")
	full := def.Full()
	if full.Events == nil || full.Events.Installer == nil {
		t.Fatalf("Full().Events = %+v", full.Events)
	}
	if yv := def.YAMLView(); yv.Events == nil {
		t.Error("YAMLView().Events is nil")
	}
}

// TestEventsExtendsExplicitEmptyPathIsInvalid: a child that sets its own empty
// path does not silently inherit the parent's; the empty path is a validation
// error, so that definition is skipped and the parent stays installable.
func TestEventsExtendsExplicitEmptyPathIsInvalid(t *testing.T) {
	root := t.TempDir()
	writeUser(t, root, "child", `extends: claude
start: [a]
events:
  path: ""
  note: child note
`)
	s, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	var warned bool
	for _, w := range s.Warnings {
		if strings.Contains(w, "events.path") {
			warned = true
		}
	}
	if !warned {
		t.Fatalf("warnings = %v, want one naming events.path", s.Warnings)
	}
	if _, err := s.Lookup("child"); err == nil {
		t.Error("a child with an explicitly empty path must be skipped, not inherit the parent's path")
	}
	if _, err := s.Lookup("claude"); err != nil {
		t.Errorf("the parent must stay valid: %v", err)
	}
}

// TestEventsPayloadControlCharacterIsInvalid: a substituted placeholder value is
// held to the same control-character rule as the argv, so a block scalar can
// never write a broken TOML basic string (or any other format) at install time.
func TestEventsPayloadControlCharacterIsInvalid(t *testing.T) {
	root := t.TempDir()
	writeUser(t, root, "child", `start: [a]
events:
  installer: {reader: toml-block}
  path: "~/child/config.toml"
  moments:
    idle: [{event: Stop}]
  payload:
    chat_field: |
      session
      id
`)
	s, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	var warned bool
	for _, w := range s.Warnings {
		if strings.Contains(w, "control character") {
			warned = true
		}
	}
	if !warned {
		t.Fatalf("warnings = %v, want one naming a control character", s.Warnings)
	}
	if _, err := s.Lookup("child"); err == nil {
		t.Error("a definition whose payload holds a control character must be skipped")
	}
}

func TestEventsExtendsChildCanClearScalars(t *testing.T) {
	root := t.TempDir()
	writeUser(t, root, "child", `extends: agy
start: [a]
events:
  reply: ""
  note: ""
  payload:
    chat_field: ""
    idle_field: ""
    mid_turn_sources: []
`)
	s, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	def, err := s.Lookup("child")
	if err != nil {
		t.Fatal(err)
	}
	if def.Events.Reply != "" || def.Events.Note != "" {
		t.Errorf("reply = %q, note = %q; an explicit empty child value must clear the parent's", def.Events.Reply, def.Events.Note)
	}
	if def.Events.Payload.ChatField != "" || def.Events.Payload.IdleField != "" || len(def.Events.Payload.MidTurnSources) != 0 {
		t.Errorf("payload = %+v; explicit empty child values must clear the parent's fields", def.Events.Payload)
	}
}

func TestEventsExtendedMomentsAndDisableEnv(t *testing.T) {
	s, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	wantMoments := map[string][]string{
		"claude":   {MomentSessionStart, MomentTurnStart, MomentToolStart, MomentToolEnd, MomentWaiting, MomentIdle, MomentSessionEnd, MomentCompact, MomentSubagentStart, MomentSubagentEnd},
		"codex":    {MomentSessionStart, MomentTurnStart, MomentToolStart, MomentToolEnd, MomentWaiting, MomentIdle, MomentSessionEnd, MomentCompact, MomentSubagentStart, MomentSubagentEnd},
		"kimi":     {MomentSessionStart, MomentTurnStart, MomentToolStart, MomentToolEnd, MomentWaiting, MomentIdle, MomentSessionEnd, MomentCompact, MomentSubagentStart, MomentSubagentEnd},
		"copilot":  {MomentSessionStart, MomentTurnStart, MomentToolStart, MomentToolEnd, MomentWaiting, MomentIdle, MomentSessionEnd, MomentCompact, MomentSubagentStart, MomentSubagentEnd},
		"pi":       {MomentSessionStart, MomentTurnStart, MomentToolStart, MomentToolEnd, MomentWaiting, MomentIdle, MomentSessionEnd, MomentCompact},
		"opencode": {MomentSessionStart, MomentTurnStart, MomentWaiting, MomentIdle, MomentCompact},
		"agy":      {MomentSessionStart, MomentTurnStart, MomentToolStart, MomentToolEnd, MomentIdle},
	}
	for name, want := range wantMoments {
		def, err := s.Lookup(name)
		if err != nil {
			t.Fatal(err)
		}
		if got := def.SortedMoments(); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: SortedMoments = %v, want %v", name, got, want)
		}
		if def.Events.DisableEnv != "GIG_HOOKS_DISABLED" {
			t.Errorf("%s: DisableEnv = %q, want GIG_HOOKS_DISABLED", name, def.Events.DisableEnv)
		}
	}

	// Child can inherit or clear disable_env via extends.
	root := t.TempDir()
	writeUser(t, root, "inh", "extends: claude\nstart: [a]\n")
	writeUser(t, root, "clr", "extends: claude\nstart: [a]\nevents:\n  disable_env: \"\"\n")
	writeUser(t, root, "ovr", "extends: claude\nstart: [a]\nevents:\n  disable_env: CUSTOM_DISABLE\n")
	s2, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(s2.Warnings) != 0 {
		t.Fatalf("warnings = %v", s2.Warnings)
	}
	if d, _ := s2.Lookup("inh"); d.Events.DisableEnv != "GIG_HOOKS_DISABLED" {
		t.Errorf("inh DisableEnv = %q", d.Events.DisableEnv)
	}
	if d, _ := s2.Lookup("clr"); d.Events.DisableEnv != "" {
		t.Errorf("clr DisableEnv = %q, want empty", d.Events.DisableEnv)
	}
	if d, _ := s2.Lookup("ovr"); d.Events.DisableEnv != "CUSTOM_DISABLE" {
		t.Errorf("ovr DisableEnv = %q", d.Events.DisableEnv)
	}
}

func TestEventsCodex_ConfigFlagLoadedAndInherited(t *testing.T) {
	s, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	codex, err := s.Lookup("codex")
	if err != nil {
		t.Fatal(err)
	}
	want := &EventConfigFlag{
		Path:    "${CODEX_HOME:-~/.codex}/config.toml",
		Section: "features",
		Key:     "codex_hooks",
	}
	if !reflect.DeepEqual(codex.Events.ConfigFlag, want) {
		t.Errorf("codex.Events.ConfigFlag = %+v, want %+v", codex.Events.ConfigFlag, want)
	}
	if !strings.Contains(codex.Events.Note, "features.codex_hooks") {
		t.Errorf("codex.Events.Note = %q, want mention of features.codex_hooks", codex.Events.Note)
	}

	root := t.TempDir()
	writeUser(t, root, "kid", "extends: codex\nstart: [codex]\n")
	s2, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	kid, err := s2.Lookup("kid")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(kid.Events.ConfigFlag, want) {
		t.Errorf("kid ConfigFlag = %+v, want inherited %+v", kid.Events.ConfigFlag, want)
	}
}
