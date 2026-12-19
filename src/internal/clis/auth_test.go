package clis

import (
	"reflect"
	"strings"
	"testing"
)

func TestDecode_UnknownKeysUnderAuth(t *testing.T) {
	for _, tc := range []struct {
		name, body, want string
	}{
		{"auth", "start: [a]\nauth: { token: x }\n", "token"},
		{"auth.check", "start: [a]\nauth: { check: { url: https://x } }\n", "url"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := decode([]byte(tc.body)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want unknown key %q named", err, tc.want)
			}
		})
	}
}

func TestValidate_Auth(t *testing.T) {
	cases := []struct {
		name, body, wantErr string
	}{
		{"full valid", "start: [a]\nauth:\n  check:\n    files: ['${X:-~/.x}/auth.json', '/etc/x/key']\n    env: [MY_API_KEY, OTHER_TOKEN]\n    argv: [mycli, auth, status]\n  login: [mycli, auth, login]\n", ""},
		{"empty auth", "start: [a]\nauth: {}\n", ""},
		{"bad file relative", "start: [a]\nauth: { check: { files: ['auth.json'] } }\n", "auth.check.files"},
		{"bad file dotdot", "start: [a]\nauth: { check: { files: ['~/.x/../auth.json'] } }\n", "auth.check.files"},
		{"bad file env default trailing dotdot", "start: [a]\nauth: { check: { files: ['${X:-~/..}/auth.json'] } }\n", "auth.check.files"},
		{"bad file env default abs trailing dotdot", "start: [a]\nauth: { check: { files: ['${X:-/a/..}'] } }\n", "auth.check.files"},
		{"bad file bare env", "start: [a]\nauth: { check: { files: ['$HOME/auth.json'] } }\n", "auth.check.files"},
		{"bad env dollar", "start: [a]\nauth: { check: { env: ['$SECRET_VAR'] } }\n", "auth.check.env"},
		{"bad env digit", "start: [a]\nauth: { check: { env: ['1KEY'] } }\n", "auth.check.env"},
		{"bad env hyphen", "start: [a]\nauth: { check: { env: ['MY-KEY'] } }\n", "auth.check.env"},
		{"bad argv empty", "start: [a]\nauth: { check: { argv: [] } }\n", "auth.check.argv"},
		{"bad argv empty first", "start: [a]\nauth: { check: { argv: ['', status] } }\n", "auth.check.argv"},
		{"bad argv placeholder", "start: [a]\nauth: { check: { argv: [cli, '{model}'] } }\n", "auth.check.argv"},
		{"bad login empty", "start: [a]\nauth: { login: [] }\n", "auth.login"},
		{"bad login empty first", "start: [a]\nauth: { login: ['', login] }\n", "auth.login"},
		{"bad login placeholder", "start: [a]\nauth: { login: [cli, '{model}'] }\n", "auth.login"},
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

func TestFlatten_AuthInheritanceAndReplacement(t *testing.T) {
	root := t.TempDir()
	writeUser(t, root, "inherits", "extends: claude\n")
	writeUser(t, root, "replaced", "extends: claude\nauth: { login: [mycli, login] }\n")
	s, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Warnings) != 0 {
		t.Fatalf("warnings = %v", s.Warnings)
	}
	inh, _ := s.Lookup("inherits")
	if inh.Auth == nil || inh.Auth.Check == nil || len(inh.Auth.Login) == 0 {
		t.Errorf("inherits.Auth = %+v, want inherited from claude", inh.Auth)
	}
	rep, _ := s.Lookup("replaced")
	if !reflect.DeepEqual(rep.Auth, &Auth{Login: []string{"mycli", "login"}}) {
		t.Errorf("replaced.Auth = %+v, want whole replacement (check cleared)", rep.Auth)
	}
}

func TestLoad_InvalidAuthFailsOpenWithWarning(t *testing.T) {
	root := t.TempDir()
	p := writeUser(t, root, "badauth", "start: [badauth]\nauth: { check: { env: ['$SECRET_VAR'] } }\n")
	s, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Lookup("badauth"); err == nil {
		t.Error("badauth loaded despite invalid auth.check.env")
	}
	if len(s.Warnings) != 1 || !strings.Contains(s.Warnings[0], p) || !strings.Contains(s.Warnings[0], "auth.check.env") {
		t.Errorf("warnings = %v, want warning naming %s and auth.check.env", s.Warnings, p)
	}
}

func TestLoad_ShippedAuth(t *testing.T) {
	s, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]Auth{
		"claude": {
			Check: &AuthCheck{
				Files: []string{"${CLAUDE_CONFIG_DIR:-~/.claude}/.credentials.json"},
				Env:   []string{"ANTHROPIC_API_KEY"},
				Argv:  []string{"claude", "auth", "status"},
			},
			Login: []string{"claude", "auth", "login"},
		},
		"codex": {
			Check: &AuthCheck{
				Files: []string{"${CODEX_HOME:-~/.codex}/auth.json"},
				Env:   []string{"OPENAI_API_KEY"},
				Argv:  []string{"codex", "login", "status"},
			},
			Login: []string{"codex", "login"},
		},
		"pi": {
			Check: &AuthCheck{
				Files: []string{"${PI_CODING_AGENT_DIR:-~/.pi/agent}/auth.json"},
				Env:   []string{"ANTHROPIC_API_KEY", "OPENAI_API_KEY", "GEMINI_API_KEY", "GOOGLE_APPLICATION_CREDENTIALS", "OPENROUTER_API_KEY"},
			},
			Login: []string{"pi", "auth", "login"},
		},
		"agy": {
			Check: &AuthCheck{
				Env:  []string{"GOOGLE_APPLICATION_CREDENTIALS", "GEMINI_API_KEY"},
				Argv: []string{"agy", "login", "--status"},
			},
			Login: []string{"agy", "login"},
		},
		"copilot": {
			Check: &AuthCheck{
				Files: []string{"${COPILOT_HOME:-~/.copilot}/config.json"},
				Env:   []string{"COPILOT_GITHUB_TOKEN", "GH_TOKEN", "GITHUB_TOKEN"},
			},
			Login: []string{"copilot", "login"},
		},
		"opencode": {
			Check: &AuthCheck{
				Files: []string{"${XDG_DATA_HOME:-~/.local/share}/opencode/auth.json", "${XDG_CONFIG_HOME:-~/.config}/opencode/openrouter.key"},
				Env:   []string{"OPENAI_API_KEY", "ANTHROPIC_API_KEY", "OPENROUTER_API_KEY"},
				Argv:  []string{"opencode", "auth", "list"},
			},
			Login: []string{"opencode", "auth", "login"},
		},
		"kimi": {
			Check: &AuthCheck{
				Files: []string{"${KIMI_CODE_HOME:-~/.kimi-code}/credentials.json", "${KIMI_CODE_HOME:-~/.kimi-code}/config.toml"},
				Env:   []string{"KIMI_API_KEY", "MOONSHOT_API_KEY"},
			},
			Login: []string{"kimi", "login"},
		},
	}

	for name, w := range want {
		t.Run(name, func(t *testing.T) {
			d, err := s.Lookup(name)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(d.Auth, &w) {
				t.Errorf("auth = %+v, want %+v", d.Auth, &w)
			}
		})
	}
}
