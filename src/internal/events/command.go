// Package events installs, removes and inspects the lifecycle-event hooks a
// tool registers in an agent CLI's own configuration. gig is not in the hot
// path: the per-CLI payload facts are substituted into the caller's command
// once, at install time, and the installed command always exits 0 while
// discarding its own output (the observer contract).
package events

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/sahil87/gig/internal/clis"
	"github.com/sahil87/gig/internal/roles"
)

// Entry is one installed hook: the moment it reports, the CLI's native event
// and matcher, and the exact command gig writes. Type, Timeout, TimeoutKind,
// MatcherPresent, RawHandler and RawGroup are carried only on the entries status
// compares (they never appear in command output); TimeoutKind keeps the JSON
// type so the number 30 and the string "30" never compare equal, MatcherPresent
// keeps a matcher of any type distinct from no matcher at all, RawHandler is the
// whole handler object's canonical form and RawGroup the owned group or named
// key around it, so any extra or missing field at either level is a difference
// too.
type Entry struct {
	Moment         string `json:"moment,omitempty"`
	Event          string `json:"event"`
	Matcher        string `json:"matcher,omitempty"`
	Command        string `json:"command"`
	Type           string `json:"-"`
	Timeout        string `json:"-"`
	TimeoutKind    string `json:"-"`
	MatcherPresent bool   `json:"-"`
	RawHandler     string `json:"-"`
	RawGroup       string `json:"-"`
	// ExtraKeys reports that an owned entry's native form carries keys gig does
	// not write (the toml-block installer's tables may gain keys), so it is not
	// exactly what install would write.
	ExtraKeys bool `json:"-"`
}

// shPrefix is the interpreter line every installed entry starts with.
const shPrefix = "/bin/sh -c "

// ValidTool reports whether name is a usable --by value (a role name).
func ValidTool(name string) bool { return roles.ValidName(name) }

// MarkedTool returns the tool whose mark owns command, or "" when the command
// is not a gig-installed entry at all. Ownership requires the exact shape gig
// writes: `/bin/sh -c `, one single-quoted body word (in the shQuote encoding),
// then the mark as the single argument after it — nothing in between.
func MarkedTool(command string) string {
	rest, ok := strings.CutPrefix(command, shPrefix)
	if !ok || !strings.HasPrefix(rest, "'") {
		return ""
	}
	i := 0
	for {
		// Inside a single-quoted segment: scan to the closing quote.
		j := strings.IndexByte(rest[i+1:], '\'')
		if j < 0 {
			return ""
		}
		close := i + 1 + j
		// shQuote escapes an embedded quote as '\'' (close, \', reopen). A
		// closing quote followed by that idiom continues the word; otherwise
		// the word ends here.
		if close+3 < len(rest) && rest[close+1] == '\\' && rest[close+2] == '\'' && rest[close+3] == '\'' {
			i = close + 3
			continue
		}
		mark, ok := strings.CutPrefix(rest[close+1:], " gig-events:")
		if !ok || !ValidTool(mark) {
			return "" // the mark must be exactly one valid tool name and nothing more
		}
		return mark
	}
}

// placeholderRE matches one {…} token in an argv element.
var placeholderRE = regexp.MustCompile(`\{[^{}]*\}`)

// The placeholders the caller's argv may carry.
const (
	phCLI            = "{cli}"
	phMoment         = "{moment}"
	phChatField      = "{chat_field}"
	phMidTurnSources = "{mid_turn_sources}"
	phIdleField      = "{idle_field}"
)

var knownPlaceholders = map[string]bool{
	phCLI: true, phMoment: true, phChatField: true, phMidTurnSources: true, phIdleField: true,
}

// MaxConfigSize bounds a config file gig reads; a larger file is refused rather
// than held in memory.
const MaxConfigSize = 4 << 20

// ValidateArgv checks the caller's argv before anything is read or written: it
// must be a non-empty command, carry no unknown placeholder, and contain no
// control character (which would break the TOML basic string or JS literal).
func ValidateArgv(argv []string) error {
	if len(argv) == 0 || argv[0] == "" {
		return usagef("a command is required after --")
	}
	for _, a := range argv {
		for _, p := range placeholderRE.FindAllString(a, -1) {
			if !knownPlaceholders[p] {
				return usagef("unknown placeholder %s (allowed: {cli}, {moment}, {chat_field}, {mid_turn_sources}, {idle_field})", p)
			}
		}
		if hasControlChar(a) {
			return usagef("the command %q contains a control character, which cannot be embedded in a hook", a)
		}
	}
	return nil
}

func hasControlChar(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

// substitute replaces the placeholders in one moment's argv. A placeholder whose
// value the CLI does not have becomes the empty string; an element that was
// exactly that placeholder becomes "", not dropped.
func substitute(argv []string, def *clis.Definition, moment string) []string {
	values := map[string]string{
		phCLI:            def.Name,
		phMoment:         moment,
		phChatField:      "",
		phMidTurnSources: "",
		phIdleField:      "",
	}
	if p := def.Events.Payload; p != nil {
		values[phChatField] = p.ChatField
		values[phMidTurnSources] = strings.Join(p.MidTurnSources, ",")
		values[phIdleField] = p.IdleField
	}
	out := make([]string, len(argv))
	for i, a := range argv {
		out[i] = placeholderRE.ReplaceAllStringFunc(a, func(p string) string { return values[p] })
	}
	return out
}

// shQuote renders s as one POSIX single-quoted word. The only character that
// cannot appear literally inside single quotes is the single quote itself, which
// is closed, emitted escaped and reopened.
func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// BuildCommand renders the installed command for one moment's argv, with the
// tool's mark as $0. The argv runs in a subshell so no argv — not even the
// shell's own `exit` builtin — can bypass the success tail: the subshell
// discards stdout and stderr and always exits 0. A definition with a reply
// (agy) prints it instead of `exit 0` so the CLI's hook contract sees a
// no-decision result.
func BuildCommand(argv []string, tool, reply string) string {
	return BuildCommandWithEnv(argv, tool, reply, "")
}

// BuildCommandWithEnv renders the installed command for one moment's argv,
// optionally suppressing hook execution when disableEnv is non-empty at runtime.
func BuildCommandWithEnv(argv []string, tool, reply, disableEnv string) string {
	quoted := make([]string, len(argv))
	for i, a := range argv {
		quoted[i] = shQuote(a)
	}
	tail := "exit 0"
	if reply != "" {
		tail = `printf "%s\n" ` + shQuote(reply)
	}
	sub := "( " + strings.Join(quoted, " ") + " ) >/dev/null 2>&1"
	if disableEnv != "" {
		sub = `[ -n "${` + disableEnv + `:-}" ] || ` + sub
	}
	body := sub + "; " + tail
	return shPrefix + shQuote(body) + " gig-events:" + tool
}

// BuildEntries renders every desired entry for def from the caller's argv, in
// vocabulary order then definition order. The argv must already be validated.
func BuildEntries(def *clis.Definition, tool string, argv []string) []Entry {
	if def.Events == nil {
		return nil
	}
	var out []Entry
	for _, moment := range def.SortedMoments() {
		sub := substitute(argv, def, moment)
		for _, h := range def.Events.Moments[moment] {
			out = append(out, Entry{
				Moment:         moment,
				Event:          h.Event,
				Matcher:        h.Matcher,
				MatcherPresent: h.Matcher != "",
				Command:        BuildCommandWithEnv(sub, tool, def.Events.Reply, def.Events.DisableEnv),
			})
		}
	}
	return out
}

// usageError is an argument or environment error: exit 2.
type usageError struct{ msg string }

func (e *usageError) Error() string { return e.msg }

func usagef(format string, args ...any) error {
	return &usageError{fmt.Sprintf(format, args...)}
}

// IsUsage reports whether err is a usage error (exit 2 rather than exit 1).
func IsUsage(err error) bool {
	var u *usageError
	return errors.As(err, &u)
}
