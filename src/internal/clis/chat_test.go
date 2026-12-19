package clis

import (
	"strings"
	"testing"
)

// loadUserOne loads a single synthetic user definition called zz and returns
// the set, the definition (nil when skipped) and the joined warnings.
func loadUserOne(t *testing.T, body string) (*Set, *Definition, string) {
	t.Helper()
	root := t.TempDir()
	writeUser(t, root, "zz", body)
	s, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	d, _ := s.Lookup("zz")
	return s, d, strings.Join(s.Warnings, "\n")
}

func TestChatLocateReadersIncludePi(t *testing.T) {
	_, d, warn := loadUserOne(t, "start: [a]\nchat: {id: '[a-z]+', locate: {reader: pi}}\n")
	if d == nil {
		t.Fatalf("a pi chat reader was rejected: %s", warn)
	}
}

func TestChatLocateReadersIncludeCopilot(t *testing.T) {
	_, d, warn := loadUserOne(t, "start: [a]\nchat: {id: '[a-z]+', locate: {reader: copilot}}\n")
	if d == nil {
		t.Fatalf("a copilot chat reader was rejected: %s", warn)
	}
}

func TestShippedCopilotLocatesChats(t *testing.T) {
	s, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.Lookup("copilot")
	if err != nil {
		t.Fatal(err)
	}
	if d.Chat == nil || d.Chat.Locate == nil || d.Chat.Locate.Reader != ChatReaderCopilot {
		t.Errorf("copilot chat.locate = %+v, want reader %q", d.Chat, ChatReaderCopilot)
	}
}

func TestChatExportAndImportValidation(t *testing.T) {
	cases := []struct{ name, body, wantErr string }{
		{"id required with export", "start: [a]\nchat: {export: {reader: claude}}\n", "chat.id"},
		{"id required with import", "start: [a]\nchat: {import: {reader: claude}}\n", "chat.id"},
		{"unknown export reader", "start: [a]\nchat: {id: '[a-z]+', export: {reader: nope}}\n", "known reader"},
		{"gemini export reader unknown", "start: [a]\nchat: {id: '[a-z]+', export: {reader: gemini}}\n", "known reader"},
		{"unknown import reader", "start: [a]\nchat: {id: '[a-z]+', import: {reader: nope}}\n", "known reader"},
		{"opencode not a native import reader", "start: [a]\nchat: {id: '[a-z]+', import: {reader: opencode}}\n", "known reader"},
		{"can.export disagrees", "start: [a]\ncan: {export: true}\nchat: {id: '[a-z]+', locate: {reader: claude}}\n", "can.export"},
		{"can.import disagrees", "start: [a]\ncan: {import: true}\nchat: {id: '[a-z]+', locate: {reader: claude}}\n", "can.import"},
		{"can.export agrees", "start: [a]\ncan: {export: true}\nchat: {id: '[a-z]+', export: {reader: opencode}}\n", ""},
		{"can.import agrees", "start: [a]\ncan: {export: true, import: true}\nchat: {id: '[a-z]+', export: {reader: pi}, import: {reader: pi}}\n", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, d, warnings := loadUserOne(t, tc.body)
			if tc.wantErr == "" {
				if d == nil {
					t.Fatalf("definition was skipped: %s", warnings)
				}
				return
			}
			if d != nil {
				t.Fatalf("definition loaded; warnings = %q", warnings)
			}
			if !strings.Contains(warnings, tc.wantErr) {
				t.Fatalf("warnings %q do not name %q", warnings, tc.wantErr)
			}
		})
	}
}

func TestShippedChatExportImportCapabilities(t *testing.T) {
	s, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]struct {
		export bool
		imp    bool
		expR   string
		impR   string
	}{
		"claude":   {true, true, ChatReaderClaude, ChatReaderClaude},
		"codex":    {true, true, ChatReaderCodex, ChatReaderCodex},
		"pi":       {true, true, ChatReaderPi, ChatReaderPi},
		"copilot":  {true, true, ChatReaderCopilot, ChatReaderCopilot},
		"opencode": {true, false, ChatReaderOpencode, ""},
		"kimi":     {true, false, ChatReaderKimi, ""},
		"agy":      {true, false, ChatReaderAgy, ""},
	}
	for name, w := range want {
		d, err := s.Lookup(name)
		if err != nil {
			t.Fatal(err)
		}
		if d.Can.Export != w.export || d.Can.Import != w.imp {
			t.Errorf("%s: can.export=%v can.import=%v, want %v %v", name, d.Can.Export, d.Can.Import, w.export, w.imp)
		}
		gotExp, gotImp := "", ""
		if d.Chat != nil && d.Chat.Export != nil {
			gotExp = d.Chat.Export.Reader
		}
		if d.Chat != nil && d.Chat.Import != nil {
			gotImp = d.Chat.Import.Reader
		}
		if gotExp != w.expR || gotImp != w.impR {
			t.Errorf("%s: chat.export=%q chat.import=%q, want %q %q", name, gotExp, gotImp, w.expR, w.impR)
		}
	}
}

func TestChatExtendsMergesExportImport(t *testing.T) {
	root := t.TempDir()
	writeUser(t, root, "kid", "extends: claude\nchat: {import: {reader: pi}}\n")
	s, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.Lookup("kid")
	if err != nil {
		t.Fatalf("kid skipped: %v (%q)", err, strings.Join(s.Warnings, "; "))
	}
	if d.Chat == nil || d.Chat.Export == nil || d.Chat.Export.Reader != ChatReaderClaude {
		t.Errorf("child did not inherit claude's chat.export: %+v", d.Chat)
	}
	if d.Chat.Import == nil || d.Chat.Import.Reader != ChatReaderPi {
		t.Errorf("child did not override chat.import: %+v", d.Chat.Import)
	}
	if !d.Can.Export || !d.Can.Import {
		t.Errorf("child can.export=%v can.import=%v, want true true", d.Can.Export, d.Can.Import)
	}
}

func TestChatValidation(t *testing.T) {
	cases := []struct{ name, body, wantErr string }{
		{"id required with resume", "start: [a]\nchat: {resume: ['--r', '{id}']}\n", "chat.id"},
		{"id required with locate", "start: [a]\nchat: {locate: {reader: claude}}\n", "chat.id"},
		{"unknown locate reader", "start: [a]\nchat: {id: '[a-z]+', locate: {reader: nope}}\n", "known reader"},
		{"unknown live reader", "start: [a]\nchat: {id: '[a-z]+', live: {reader: nope}}\n", "known reader"},
		{"locate sets both", "start: [a]\nchat: {id: '[a-z]+', locate: {reader: claude, export: [opencode, export, '{id}']}}\n", "both"},
		{"locate sets neither", "start: [a]\nchat: {id: '[a-z]+', locate: {}}\n", "locate"},
		{"export missing id", "start: [a]\nchat: {id: '[a-z]+', locate: {export: [opencode, export]}}\n", "{id}"},
		{"resume missing id", "start: [a]\nchat: {id: '[a-z]+', resume: ['--r']}\n", "{id}"},
		{"fork missing id", "start: [a]\nchat: {id: '[a-z]+', fork: ['--f']}\n", "{id}"},
		{"resume takes another placeholder", "start: [a]\nchat: {id: '[a-z]+', resume: ['{model}']}\n", "{model}"},
		{"bad id regex", "start: [a]\nchat: {id: '[', locate: {reader: claude}}\n", "chat.id"},
		{"start_prompt stdin", "start: [a]\nstart_prompt: stdin\n", "start_prompt"},
		{"can.resume disagrees", "start: [a]\ncan: {resume: true}\nchat: {id: '[a-z]+', locate: {reader: claude}}\n", "can.resume"},
		{"can.fork disagrees", "start: [a]\ncan: {fork: true}\n", "can.fork"},
		{"full chat facts", "start: [a]\nchat: {id: '[a-z]+', locate: {reader: claude}, live: {reader: claude}, resume: ['--r', '{id}'], fork: ['--f', '{id}']}\nstart_prompt: 'flag:--p'\n", ""},
		{"can.resume agrees", "start: [a]\ncan: {resume: true}\nchat: {id: '[a-z]+', resume: ['--r', '{id}']}\n", ""},
		{"export argv is valid", "start: [a]\nchat: {id: 'ses_[a-z]+', locate: {export: [opencode, export, '--', '{id}']}}\n", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, d, warnings := loadUserOne(t, tc.body)
			if tc.wantErr == "" {
				if d == nil {
					t.Fatalf("definition was skipped: %s", warnings)
				}
				return
			}
			if d != nil {
				t.Fatalf("definition loaded; warnings = %q", warnings)
			}
			if !strings.Contains(warnings, tc.wantErr) {
				t.Fatalf("warnings %q do not name %q", warnings, tc.wantErr)
			}
		})
	}
}

func TestChatIDPatternIsAnchored(t *testing.T) {
	_, d, warnings := loadUserOne(t, "start: [a]\nchat: {id: '[a-z]{4}', locate: {reader: claude}}\n")
	if d == nil {
		t.Fatalf("definition skipped: %s", warnings)
	}
	if !d.ChatIDMatches("abcd") || d.ChatIDMatches("xabcdx") {
		t.Errorf("chat.id pattern is not anchored: abcd=%v xabcdx=%v",
			d.ChatIDMatches("abcd"), d.ChatIDMatches("xabcdx"))
	}
}

func TestChatExtendsMergesPerSubkey(t *testing.T) {
	root := t.TempDir()
	writeUser(t, root, "kid", "extends: claude\nstart_prompt: 'flag:--x'\nchat: {fork: ['--fork', '{id}']}\n")
	s, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.Lookup("kid")
	if err != nil {
		t.Fatalf("kid skipped: %v (%q)", err, strings.Join(s.Warnings, "; "))
	}
	if d.Chat == nil {
		t.Fatal("kid has no chat")
	}
	if d.Chat.ID == "" || d.Chat.Locate == nil || d.Chat.Locate.Reader != "claude" {
		t.Errorf("child did not inherit claude's id/locate: %+v", d.Chat)
	}
	if len(d.Chat.Resume) == 0 {
		t.Error("child did not inherit claude's chat.resume")
	}
	if got := strings.Join(d.Chat.Fork, " "); got != "--fork {id}" {
		t.Errorf("child fork = %q", got)
	}
	if d.StartPrompt != "flag:--x" {
		t.Errorf("child start_prompt = %q, want the child's scalar", d.StartPrompt)
	}
}

func TestChatUserOverrideReplacesShipped(t *testing.T) {
	root := t.TempDir()
	writeUser(t, root, "claude", "start: [claude, --mine]\nchat: {id: '[a-z]+', locate: {reader: agy}}\n")
	s, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.Lookup("claude")
	if err != nil {
		t.Fatal(err)
	}
	if d.Source != SourceUser || d.Chat.Locate.Reader != "agy" {
		t.Errorf("override not in effect: source=%s chat=%+v", d.Source, d.Chat)
	}
}

// An alternation anchored on opposite ends still gets the full-string wrap.
func TestChatIDAlternationIsFullyAnchored(t *testing.T) {
	_, d, warnings := loadUserOne(t, "start: [a]\nchat: {id: '^a|b$', locate: {reader: claude}}\n")
	if d == nil {
		t.Fatalf("definition skipped: %s", warnings)
	}
	if !d.ChatIDMatches("a") || !d.ChatIDMatches("b") {
		t.Error("the full anchors must still match their own branches")
	}
	if d.ChatIDMatches("axx") || d.ChatIDMatches("xb") {
		t.Error("a partially anchored alternation admitted a partial id")
	}
}
