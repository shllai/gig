package doctor

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/sahil87/gig/internal/auth"
	"github.com/sahil87/gig/internal/clis"
	"github.com/sahil87/gig/internal/launch"
	"github.com/sahil87/gig/internal/resolve"
)

// CheckAuthPrefix names one installed roster CLI's auth-readiness row, e.g.
// auth:claude.
const CheckAuthPrefix = "auth:"

var shellSafeArgRE = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)

func hasAuthCheck(def *clis.Definition) bool {
	if def.Auth == nil || def.Auth.Check == nil {
		return false
	}
	c := def.Auth.Check
	return len(c.Files) > 0 || len(c.Env) > 0 || len(c.Argv) > 0
}

func authChecks(definitions []*clis.Definition, used map[string][]resolve.Decision) []Check {
	var targets []*clis.Definition
	for _, def := range definitions {
		if len(used[def.Name]) == 0 || !hasAuthCheck(def) || !launch.Installed(def) {
			continue
		}
		targets = append(targets, def)
	}
	if len(targets) == 0 {
		return nil
	}
	results := auth.CheckAll(context.Background(), targets, func(*clis.Definition) bool { return true })
	var checks []Check
	for _, res := range results {
		switch res.Status {
		case auth.StatusReady:
			checks = append(checks, Check{
				Name:   CheckAuthPrefix + res.CLI,
				Status: OK,
				Detail: fmt.Sprintf("ready (%s)", res.Method),
			})
		case auth.StatusUnauthenticated:
			detail := "not signed in"
			if len(res.Login) > 0 {
				detail += "; run " + quoteArgv(res.Login)
			}
			checks = append(checks, Check{
				Name:   CheckAuthPrefix + res.CLI,
				Status: Warn,
				Detail: detail,
			})
		}
	}
	return checks
}

func quoteArgv(argv []string) string {
	parts := make([]string, len(argv))
	for i, a := range argv {
		if shellSafeArgRE.MatchString(a) {
			parts[i] = a
		} else {
			parts[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
		}
	}
	return strings.Join(parts, " ")
}
