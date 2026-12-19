package clis

import (
	"reflect"
	"strings"
	"testing"
)

func TestDecode_UnknownKeysUnderQuota(t *testing.T) {
	if _, err := decode([]byte("start: [a]\nquota: { url: https://x }\n")); err == nil || !strings.Contains(err.Error(), "url") {
		t.Errorf("err = %v, want unknown key %q named", err, "url")
	}
}

func TestValidate_Quota(t *testing.T) {
	cases := []struct {
		name, body, wantErr string
	}{
		{"valid reader codex", "start: [a]\nquota: { reader: codex }\n", ""},
		{"valid argv", "start: [a]\nquota: { argv: [mytool, quota] }\n", ""},
		{"empty quota", "start: [a]\nquota: {}\n", "quota"},
		{"both reader and argv", "start: [a]\nquota: { reader: codex, argv: [mytool] }\n", "quota"},
		{"unknown reader", "start: [a]\nquota: { reader: claude }\n", "quota.reader"},
		{"empty argv", "start: [a]\nquota: { argv: [] }\n", "quota.argv"},
		{"empty first argv", "start: [a]\nquota: { argv: ['', quota] }\n", "quota.argv"},
		{"empty element in argv", "start: [a]\nquota: { argv: [mytool, ''] }\n", "quota.argv"},
		{"placeholder in argv", "start: [a]\nquota: { argv: [mytool, '{model}'] }\n", "quota.argv"},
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
		})
	}
}

func TestFlatten_QuotaInheritanceAndReplacement(t *testing.T) {
	root := t.TempDir()
	writeUser(t, root, "inherits", "extends: codex\n")
	writeUser(t, root, "replaced", "extends: codex\nquota: { argv: [mycli, quota] }\n")
	s, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Warnings) != 0 {
		t.Fatalf("warnings = %v", s.Warnings)
	}
	inh, _ := s.Lookup("inherits")
	if !reflect.DeepEqual(inh.Quota, &Quota{Reader: QuotaReaderCodex}) {
		t.Errorf("inherits.Quota = %+v, want inherited codex reader", inh.Quota)
	}
	rep, _ := s.Lookup("replaced")
	if !reflect.DeepEqual(rep.Quota, &Quota{Argv: []string{"mycli", "quota"}}) {
		t.Errorf("replaced.Quota = %+v, want whole replacement argv", rep.Quota)
	}
}

func TestLoad_InvalidQuotaFailsOpenWithWarning(t *testing.T) {
	root := t.TempDir()
	p := writeUser(t, root, "badquota", "start: [badquota]\nquota: { reader: bogus }\n")
	s, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Lookup("badquota"); err == nil {
		t.Error("badquota loaded despite invalid quota.reader")
	}
	if len(s.Warnings) != 1 || !strings.Contains(s.Warnings[0], p) || !strings.Contains(s.Warnings[0], "quota.reader") {
		t.Errorf("warnings = %v, want warning naming %s and quota.reader", s.Warnings, p)
	}
}

func TestLoad_ShippedQuota(t *testing.T) {
	s, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	codex, err := s.Lookup("codex")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(codex.Quota, &Quota{Reader: QuotaReaderCodex}) {
		t.Errorf("codex.Quota = %+v, want {Reader: codex}", codex.Quota)
	}
	for _, name := range []string{"agy", "claude", "copilot", "kimi", "opencode", "pi"} {
		d, err := s.Lookup(name)
		if err != nil {
			t.Fatal(err)
		}
		if d.Quota != nil {
			t.Errorf("%s.Quota = %+v, want nil", name, d.Quota)
		}
	}
}
