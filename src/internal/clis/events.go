package clis

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

var tomlBareKeyRE = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// The built-in installers an `events.installer.reader` may name.
const (
	InstallerNestedJSON     = "nested-json"
	InstallerNamedJSON      = "named-json"
	InstallerHookFile       = "hook-file"
	InstallerTOMLBlock      = "toml-block"
	InstallerOpenCodePlugin = "opencode-plugin"
	InstallerPiExtension    = "pi-extension"
)

// Installers lists the known installers, in the order error messages name them.
var Installers = []string{
	InstallerNestedJSON, InstallerNamedJSON, InstallerHookFile,
	InstallerTOMLBlock, InstallerOpenCodePlugin, InstallerPiExtension,
}

// checkRawEvents validates one file's events block on its own. Installer and
// path may be inherited, so they are checked after flatten (checkEvents).
func checkRawEvents(e *rawEvents) error {
	if e == nil {
		return nil
	}
	if e.Installer == nil && e.Path == nil && e.DisableEnv == nil && e.ConfigFlag == nil && e.Moments == nil && e.Payload == nil && e.Reply == nil && e.Note == nil {
		return errors.New("events must set at least one key")
	}
	if e.Installer != nil {
		if e.Installer.Reader == "" {
			return errors.New("events.installer.reader is required")
		}
		if !slices.Contains(Installers, e.Installer.Reader) {
			return fmt.Errorf("events.installer.reader %q is not a known installer (known: %s)", e.Installer.Reader, strings.Join(Installers, ", "))
		}
	}
	if e.Path != nil && !validSkillDir(*e.Path) {
		return fmt.Errorf("events.path %q must be ~, a ~/ or / path, or ${NAME:-default} with a ~/-, /- or ~-default", *e.Path)
	}
	if e.DisableEnv != nil && *e.DisableEnv != "" && !envNameRE.MatchString(*e.DisableEnv) {
		return fmt.Errorf("events.disable_env %q must be a bare environment variable name", *e.DisableEnv)
	}
	if err := checkConfigFlag(e.ConfigFlag); err != nil {
		return err
	}
	if e.Moments != nil {
		if err := checkMoments(e.Moments); err != nil {
			return err
		}
	}
	if e.Payload != nil {
		if err := checkRawPayload(e.Payload); err != nil {
			return err
		}
	}
	return nil
}

// hasControlChar reports whether s holds a character argv substitution could
// never write into a hook format (a control character below 0x20 or DEL).
func hasControlChar(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

// checkRawPayload holds a definition's payload facts to the same
// control-character rule as the argv: they are substituted into the installed
// command at install time, so a raw control character could break the TOML
// basic string or the JS literal it lands in.
func checkRawPayload(p *rawEventPayload) error {
	if p == nil {
		return nil
	}
	fields := []struct {
		name  string
		value *string
	}{
		{"chat_field", p.ChatField},
		{"idle_field", p.IdleField},
	}
	for _, f := range fields {
		if f.value != nil && hasControlChar(*f.value) {
			return fmt.Errorf("events.payload.%s must not contain a control character", f.name)
		}
	}
	for _, s := range p.MidTurnSources {
		if hasControlChar(s) {
			return errors.New("events.payload.mid_turn_sources must not contain a control character")
		}
	}
	return nil
}

// checkPayload is checkRawPayload over the merged definition.
func checkPayload(p *EventPayload) error {
	if p == nil {
		return nil
	}
	for name, value := range map[string]string{"chat_field": p.ChatField, "idle_field": p.IdleField} {
		if hasControlChar(value) {
			return fmt.Errorf("events.payload.%s must not contain a control character", name)
		}
	}
	for _, s := range p.MidTurnSources {
		if hasControlChar(s) {
			return errors.New("events.payload.mid_turn_sources must not contain a control character")
		}
	}
	return nil
}

func checkMoments(moments map[string][]EventHook) error {
	if len(moments) == 0 {
		return errors.New("events.moments must name at least one moment")
	}
	for moment, hooks := range moments {
		if !slices.Contains(Moments, moment) {
			return fmt.Errorf("events.moments: %q is not a known moment (known: %s)", moment, strings.Join(Moments, ", "))
		}
		if len(hooks) == 0 {
			return fmt.Errorf("events.moments.%s must not be empty", moment)
		}
		for i, h := range hooks {
			if h.Event == "" {
				return fmt.Errorf("events.moments.%s[%d].event is required", moment, i)
			}
		}
	}
	return nil
}

func checkConfigFlag(cf *EventConfigFlag) error {
	if cf == nil {
		return nil
	}
	if !validSkillDir(cf.Path) {
		return fmt.Errorf("events.config_flag.path %q must be ~, a ~/ or / path, or ${NAME:-default} with a ~/-, /- or ~-default", cf.Path)
	}
	if !tomlBareKeyRE.MatchString(cf.Section) {
		return fmt.Errorf("events.config_flag.section %q must be a bare TOML key matching ^[A-Za-z0-9_-]+$", cf.Section)
	}
	if !tomlBareKeyRE.MatchString(cf.Key) {
		return fmt.Errorf("events.config_flag.key %q must be a bare TOML key matching ^[A-Za-z0-9_-]+$", cf.Key)
	}
	return nil
}

// checkEvents validates the merged events block: installer and path are
// required once any events key is set.
func checkEvents(e *Events) error {
	if e == nil {
		return nil
	}
	if e.Installer == nil {
		return errors.New("events.installer is required")
	}
	if !slices.Contains(Installers, e.Installer.Reader) {
		return fmt.Errorf("events.installer.reader %q is not a known installer (known: %s)", e.Installer.Reader, strings.Join(Installers, ", "))
	}
	if e.Path == "" {
		return errors.New("events.path is required")
	}
	if e.DisableEnv != "" && !envNameRE.MatchString(e.DisableEnv) {
		return fmt.Errorf("events.disable_env %q must be a bare environment variable name", e.DisableEnv)
	}
	if err := checkConfigFlag(e.ConfigFlag); err != nil {
		return err
	}
	if err := checkMoments(e.Moments); err != nil {
		return err
	}
	return checkPayload(e.Payload)
}

// overlayEvents merges one definition's events over what its parents set.
// Present keys are child-wins — including an explicitly empty reply, note or
// payload field, which clears the parent's value — moments merge per moment,
// and payload merges per field.
func overlayEvents(d *Definition, e *rawEvents) {
	if e == nil {
		return
	}
	if d.Events == nil {
		d.Events = &Events{Moments: map[string][]EventHook{}}
	}
	if e.Installer != nil {
		d.Events.Installer = e.Installer
	}
	if e.Path != nil {
		d.Events.Path = *e.Path
	}
	if e.DisableEnv != nil {
		d.Events.DisableEnv = *e.DisableEnv
	}
	if e.ConfigFlag != nil {
		d.Events.ConfigFlag = e.ConfigFlag
	}
	if e.Reply != nil {
		d.Events.Reply = *e.Reply
	}
	if e.Note != nil {
		d.Events.Note = *e.Note
	}
	for moment, hooks := range e.Moments {
		d.Events.Moments[moment] = hooks
	}
	if e.Payload != nil {
		if d.Events.Payload == nil {
			d.Events.Payload = &EventPayload{}
		}
		if e.Payload.ChatField != nil {
			d.Events.Payload.ChatField = *e.Payload.ChatField
		}
		if e.Payload.MidTurnSources != nil {
			d.Events.Payload.MidTurnSources = e.Payload.MidTurnSources
		}
		if e.Payload.IdleField != nil {
			d.Events.Payload.IdleField = *e.Payload.IdleField
		}
	}
}

// SortedMoments returns the definition's moments in vocabulary order.
func (d *Definition) SortedMoments() []string {
	if d.Events == nil {
		return nil
	}
	var out []string
	for _, m := range Moments {
		if len(d.Events.Moments[m]) > 0 {
			out = append(out, m)
		}
	}
	return out
}

// HasEvents reports whether the definition carries an events block.
func (d *Definition) HasEvents() bool { return d.Events != nil }
