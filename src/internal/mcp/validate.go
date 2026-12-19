package mcp

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"github.com/sahil87/gig/internal/clis"
	"github.com/sahil87/gig/internal/roles"
)

var (
	serverNameRE = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}$`)
	envKeyRE     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// ValidTool reports whether name is a valid --by tool name.
func ValidTool(name string) bool { return roles.ValidName(name) }

// ValidServerName reports whether name is a valid MCP server identifier.
func ValidServerName(name string) bool { return serverNameRE.MatchString(name) }

func hasControlOrSpace(s string, disallowSpace bool) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
		if disallowSpace && unicode.IsSpace(r) {
			return true
		}
	}
	return false
}

// ValidateArgv validates a stdio MCP server's command argv.
func ValidateArgv(argv []string) error {
	if len(argv) == 0 || argv[0] == "" {
		return errors.New("a non-empty command is required after --")
	}
	for _, a := range argv {
		if hasControlOrSpace(a, false) {
			return errors.New("command arguments must not contain control characters")
		}
	}
	return nil
}

// ValidateURL validates an HTTP/SSE MCP server URL, refusing embedded userinfo
// without echoing any credentials (Constitution VII).
func ValidateURL(raw string) (string, error) {
	if raw == "" {
		return "", errors.New("--url must not be empty")
	}
	if hasControlOrSpace(raw, true) {
		return "", errors.New("--url must not contain whitespace or control characters")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", errors.New("--url is not a valid URL")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("--url scheme must be http or https, got %q", u.Scheme)
	}
	if u.Hostname() == "" {
		return "", errors.New("--url must include a host")
	}
	if u.User != nil {
		return "", errors.New("--url must not contain embedded credentials")
	}
	return raw, nil
}

// RedactURL strips embedded userinfo from a URL read out of a config file so
// `gig mcp ls` never emits credentials (Constitution VII).
func RedactURL(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "[redacted-url]"
	}
	if u.User != nil {
		u.User = nil
		return u.String()
	}
	return raw
}

// ParseEnvFlags parses repeatable KEY=VAL flags, requiring $NAME references or
// boolean toggles and never echoing rejected values (Constitution VII).
func ParseEnvFlags(items []string) (map[string]string, error) {
	if len(items) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(items))
	for _, item := range items {
		key, val, ok := strings.Cut(item, "=")
		if !ok {
			return nil, errors.New("--env entry must be KEY=VALUE (missing '=')")
		}
		if !envKeyRE.MatchString(key) {
			return nil, fmt.Errorf("--env %q is not a valid environment variable name", key)
		}
		if !clis.IsEnvRef(val) && !clis.IsEnvToggle(val) {
			return nil, fmt.Errorf("--env %s: value must be a $NAME reference or boolean toggle (0, 1, true, false)", key)
		}
		out[key] = val
	}
	return out, nil
}
