package clis

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestDecode_UnknownKeysUnderACP(t *testing.T) {
	if _, err := decode([]byte("start: [a]\nacp: { argv: [a, acp], extra: x }\n")); err == nil || !strings.Contains(err.Error(), "extra") {
		t.Errorf("err = %v, want unknown key %q named", err, "extra")
	}
}

func TestValidate_ACP(t *testing.T) {
	cases := []struct {
		name, body, wantErr string
	}{
		{
			"native acp",
			"start: [a]\nacp:\n  argv: [opencode, acp]\n",
			"",
		},
		{
			"adapter acp with env",
			"start: [a]\nacp:\n  argv: [claude-agent-acp]\n  adapter: true\n  env:\n    FOO: $BAR\n    TOGGLE: '1'\n    BOOL: true\n",
			"",
		},
		{
			"empty acp block",
			"start: [a]\nacp: {}\n",
			"acp.argv",
		},
		{
			"empty argv",
			"start: [a]\nacp: { argv: [] }\n",
			"acp.argv",
		},
		{
			"empty first argv element",
			"start: [a]\nacp: { argv: ['', acp] }\n",
			"acp.argv",
		},
		{
			"empty second argv element",
			"start: [a]\nacp: { argv: [opencode, ''] }\n",
			"acp.argv[1]",
		},
		{
			"placeholder in argv",
			"start: [a]\nacp: { argv: [opencode, '{model}'] }\n",
			"acp.argv",
		},
		{
			"literal secret in acp.env",
			"start: [a]\nacp:\n  argv: [opencode, acp]\n  env:\n    SECRET_KEY: sk-super-secret-value\n",
			`acp.env "SECRET_KEY"`,
		},
		{
			"non-toggle int in acp.env",
			"start: [a]\nacp:\n  argv: [opencode, acp]\n  env:\n    K: '2'\n",
			`acp.env "K"`,
		},
		{
			"mixed case bool in acp.env",
			"start: [a]\nacp:\n  argv: [opencode, acp]\n  env:\n    K: 'True'\n",
			`acp.env "K"`,
		},
		{
			"empty string in acp.env",
			"start: [a]\nacp:\n  argv: [opencode, acp]\n  env:\n    K: ''\n",
			`acp.env "K"`,
		},
		{
			"brace form in acp.env",
			"start: [a]\nacp:\n  argv: [opencode, acp]\n  env:\n    K: '${X}'\n",
			`acp.env "K"`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r, err := decode([]byte(c.body))
			if err == nil {
				err = r.validate()
			}
			switch {
			case c.wantErr == "" && err != nil:
				t.Errorf("unexpected error %v", err)
			case c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)):
				t.Errorf("err = %v, want it to contain %q", err, c.wantErr)
			}
			if err != nil && strings.Contains(err.Error(), "sk-super-secret-value") {
				t.Errorf("error echoed secret value: %v", err)
			}
		})
	}
}

func TestFlatten_ACPInheritanceAndReplaceWhole(t *testing.T) {
	root := t.TempDir()
	writeUser(t, root, "parent", `start: [parent]
acp:
  argv: [parent, acp]
  env:
    A: $A_SRC
`)
	writeUser(t, root, "inherits", "extends: parent\n")
	writeUser(t, root, "replaced", `extends: parent
acp:
  argv: [kid-acp]
  adapter: true
`)
	s, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Warnings) != 0 {
		t.Fatalf("warnings = %v", s.Warnings)
	}
	parent, err := s.Lookup("parent")
	if err != nil {
		t.Fatal(err)
	}
	inh, err := s.Lookup("inherits")
	if err != nil {
		t.Fatal(err)
	}
	if !inh.Can.ACP || !reflect.DeepEqual(inh.ACP, parent.ACP) {
		t.Errorf("inherits: can.acp=%v acp=%+v, want %+v", inh.Can.ACP, inh.ACP, parent.ACP)
	}
	rep, err := s.Lookup("replaced")
	if err != nil {
		t.Fatal(err)
	}
	wantRep := &ACP{Argv: []string{"kid-acp"}, Adapter: true}
	if !rep.Can.ACP || !reflect.DeepEqual(rep.ACP, wantRep) {
		t.Errorf("replaced: can.acp=%v acp=%+v, want %+v (env cleared on replace-whole)", rep.Can.ACP, rep.ACP, wantRep)
	}
	// Mutating child must not mutate parent.
	rep.ACP.Argv[0] = "mutated"
	if parent.ACP.Argv[0] != "parent" {
		t.Errorf("parent.ACP mutated: %+v", parent.ACP)
	}
	inh.ACP.Env["B"] = "$B_SRC"
	if _, ok := parent.ACP.Env["B"]; ok {
		t.Errorf("parent.ACP.Env mutated: %+v", parent.ACP.Env)
	}
}

func TestFlatten_CanACPDerivedAndConflictRefusal(t *testing.T) {
	root := t.TempDir()
	writeUser(t, root, "no-acp", "start: [a]\n")
	writeUser(t, root, "with-acp", "start: [a]\nacp: { argv: [a, acp] }\n")
	writeUser(t, root, "matching-true", "start: [a]\nacp: { argv: [a, acp] }\ncan: { acp: true }\n")
	writeUser(t, root, "conflict-false", "start: [a]\nacp: { argv: [a, acp] }\ncan: { acp: false }\n")
	writeUser(t, root, "conflict-true", "start: [a]\ncan: { acp: true }\n")
	writeUser(t, root, "child-conflict", "extends: with-acp\ncan: { acp: false }\n")

	s, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if d, err := s.Lookup("no-acp"); err != nil || d.Can.ACP {
		t.Errorf("no-acp: err=%v can.acp=%v, want false", err, d != nil && d.Can.ACP)
	}
	if d, err := s.Lookup("with-acp"); err != nil || !d.Can.ACP {
		t.Errorf("with-acp: err=%v can.acp=%v, want true", err, d != nil && d.Can.ACP)
	}
	if d, err := s.Lookup("matching-true"); err != nil || !d.Can.ACP {
		t.Errorf("matching-true: err=%v can.acp=%v, want true", err, d != nil && d.Can.ACP)
	}
	for _, bad := range []string{"conflict-false", "conflict-true", "child-conflict"} {
		if _, err := s.Lookup(bad); err == nil {
			t.Errorf("%s should have been refused due to can.acp conflict", bad)
		}
	}
	joined := strings.Join(s.Warnings, "\n")
	if !strings.Contains(joined, "can.acp disagrees with acp (acp.argv decides it)") {
		t.Errorf("warnings = %v, want can.acp disagreement message", s.Warnings)
	}
}

func TestFlatten_DiscoverReaderACPRequiresACPArgv(t *testing.T) {
	root := t.TempDir()
	writeUser(t, root, "missing-acp", "start: [a]\ndiscover: { reader: acp }\n")
	writeUser(t, root, "valid-acp", "start: [a]\nacp: { argv: [a, acp] }\ndiscover: { reader: acp }\n")
	writeUser(t, root, "inherited-acp", "extends: opencode\ndiscover: { reader: acp }\n")

	s, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Lookup("missing-acp"); err == nil {
		t.Error("missing-acp should fail flatten without acp.argv")
	}
	if !strings.Contains(strings.Join(s.Warnings, "\n"), `discover.reader "acp" requires acp.argv`) {
		t.Errorf("warnings = %v, want discover.reader acp requirement", s.Warnings)
	}
	for _, okName := range []string{"valid-acp", "inherited-acp"} {
		d, err := s.Lookup(okName)
		if err != nil || d.Discover == nil || d.Discover.Reader != ReaderACP {
			t.Errorf("%s: err=%v discover=%+v", okName, err, d)
		}
	}
}

func TestLoad_InvalidACPFailsOpenWithWarning(t *testing.T) {
	root := t.TempDir()
	p := writeUser(t, root, "badacp", "start: [badacp]\nacp:\n  argv: [badacp, acp]\n  env: { KEY: secret-val }\n")
	s, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Lookup("badacp"); err == nil {
		t.Error("badacp loaded despite invalid acp.env")
	}
	if len(s.Warnings) != 1 || !strings.Contains(s.Warnings[0], p) || !strings.Contains(s.Warnings[0], `acp.env "KEY"`) {
		t.Errorf("warnings = %v, want warning naming %s and acp.env", s.Warnings, p)
	}
	if strings.Contains(s.Warnings[0], "secret-val") {
		t.Errorf("warning leaked secret value: %s", s.Warnings[0])
	}
}

func TestLoad_ShippedACPFacts(t *testing.T) {
	s, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Warnings) != 0 {
		t.Fatalf("warnings = %v", s.Warnings)
	}
	want := map[string]ACP{
		"agy":      {Argv: []string{"agy", "acp"}, Auth: map[string]string{"GEMINI_API_KEY": "gemini-api-key"}},
		"claude":   {Argv: []string{"claude-agent-acp"}, Adapter: true},
		"codex":    {Argv: []string{"codex-acp"}, Adapter: true, Auth: map[string]string{"OPENAI_API_KEY": "api-key"}},
		"copilot":  {Argv: []string{"copilot", "--acp"}},
		"kimi":     {Argv: []string{"kimi", "acp"}},
		"opencode": {Argv: []string{"opencode", "acp"}},
		"pi":       {Argv: []string{"pi-acp"}, Adapter: true},
	}
	for name, w := range want {
		t.Run(name, func(t *testing.T) {
			d, err := s.Lookup(name)
			if err != nil {
				t.Fatal(err)
			}
			if !d.Can.ACP {
				t.Errorf("%s: Can.ACP = false, want true", name)
			}
			if !reflect.DeepEqual(d.ACP, &w) {
				t.Errorf("acp = %+v, want %+v", d.ACP, &w)
			}
			if full := d.Full(); !reflect.DeepEqual(full.ACP, &w) || !full.Can.ACP {
				t.Errorf("Full().ACP = %+v Can.ACP=%v, want %+v", full.ACP, full.Can.ACP, &w)
			}
			if yv := d.YAMLView(); !reflect.DeepEqual(yv.ACP, &w) || !yv.Can.ACP {
				t.Errorf("YAMLView().ACP = %+v Can.ACP=%v, want %+v", yv.ACP, yv.Can.ACP, &w)
			}
			sumJSON, err := json.Marshal(d.Summary())
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(sumJSON), `"acp":`) && !strings.Contains(string(sumJSON), `"can":{`) {
				t.Errorf("Summary() JSON leaked top-level acp: %s", sumJSON)
			}
			// Top-level "acp" must not be present on Summary(); only "can.acp" is.
			var sumMap map[string]any
			if err := json.Unmarshal(sumJSON, &sumMap); err != nil {
				t.Fatal(err)
			}
			if _, ok := sumMap["acp"]; ok {
				t.Errorf("Summary() JSON must omit top-level acp, got %s", sumJSON)
			}
		})
	}
}
