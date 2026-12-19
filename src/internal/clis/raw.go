package clis

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/sahil87/gig/internal/roles"
)

// raw is one definition file as written, before `extends` is flattened. Fields
// are optional here because a child may inherit them; validate checks what a
// single file can be checked for on its own.
type raw struct {
	Description  string               `yaml:"description"`
	Extends      string               `yaml:"extends"`
	Meta         *Meta                `yaml:"meta"`
	Home         *Home                `yaml:"home"`
	Instructions *Instructions        `yaml:"instructions"`
	Commands     *Commands            `yaml:"commands"`
	Start        []string             `yaml:"start"`
	Run          []string             `yaml:"run"`
	Approval     *Approval            `yaml:"approval"`
	Prompt       string               `yaml:"prompt"`
	Roles        map[string]RoleEntry `yaml:"roles"`
	Can          rawCan               `yaml:"can"`
	Env          map[string]string    `yaml:"env"`
	SkillPrefix  string               `yaml:"skill_prefix"`
	Discover     *Discover            `yaml:"discover"`
	Process      *rawProcess          `yaml:"process"`
	Skills       *Skills              `yaml:"skills"`
	Screen       *Screen              `yaml:"screen"`
	Chat         *rawChat             `yaml:"chat"`
	Events       *rawEvents           `yaml:"events"`
	MCP          *MCP                 `yaml:"mcp"`
	ACP          *ACP                 `yaml:"acp"`
	Auth         *Auth                `yaml:"auth"`
	Install      *Install             `yaml:"install"`
	Quota        *Quota               `yaml:"quota"`
	StartPrompt  string               `yaml:"start_prompt"`
	Verified     string               `yaml:"verified"`
}

// rawEvents keeps every events sub-key apart so `extends` can merge per key.
// Reply, note, path and the string payload fields are pointers so a child can
// set (or clear) a parent's value — an explicitly empty path wins, and is then
// a validation error rather than a silent inherit.
type rawEvents struct {
	Installer  *EventInstaller        `yaml:"installer"`
	Path       *string                `yaml:"path"`
	DisableEnv *string                `yaml:"disable_env"`
	ConfigFlag *EventConfigFlag       `yaml:"config_flag"`
	Moments    map[string][]EventHook `yaml:"moments"`
	Payload    *rawEventPayload       `yaml:"payload"`
	Reply      *string                `yaml:"reply"`
	Note       *string                `yaml:"note"`
}

// rawEventPayload keeps every payload field apart so `extends` can merge per
// field.
type rawEventPayload struct {
	ChatField      *string  `yaml:"chat_field"`
	MidTurnSources []string `yaml:"mid_turn_sources"`
	IdleField      *string  `yaml:"idle_field"`
}

// rawChat keeps every chat sub-key apart so `extends` can merge per key.
type rawChat struct {
	ID     string      `yaml:"id"`
	Locate *ChatLocate `yaml:"locate"`
	Live   *ChatReader `yaml:"live"`
	Export *ChatReader `yaml:"export"`
	Import *ChatReader `yaml:"import"`
	Resume []string    `yaml:"resume"`
	Fork   []string    `yaml:"fork"`
}

// chat converts the raw chat into the merged definition's Chat.
func (c *rawChat) chat() *Chat {
	if c == nil {
		return nil
	}
	return &Chat{ID: c.ID, Locate: c.Locate, Live: c.Live, Export: c.Export, Import: c.Import, Resume: c.Resume, Fork: c.Fork}
}

// rawProcess keeps "host absent" apart from "host is an empty string", so a
// supplied host can be required to be non-empty.
type rawProcess struct {
	Binary  string   `yaml:"binary"`
	Comm    []string `yaml:"comm"`
	Host    *string  `yaml:"host"`
	Version []string `yaml:"version"`
}

// rawCan keeps "unset" apart from "false" so `can` merges per field.
type rawCan struct {
	Run      *bool    `yaml:"run"`
	Effort   []string `yaml:"effort"`
	Approval []string `yaml:"approval"`
	Resume   *bool    `yaml:"resume"`
	Fork     *bool    `yaml:"fork"`
	Export   *bool    `yaml:"export"`
	Import   *bool    `yaml:"import"`
	ACP      *bool    `yaml:"acp"`
	Native   *bool    `yaml:"native"`
}

// The placeholders a `start` or `run` argument may carry.
const (
	PlaceholderModel    = "{model}"
	PlaceholderEffort   = "{effort}"
	PlaceholderDir      = "{dir}"
	PlaceholderRole     = "{role}"
	PlaceholderApproval = "{approval}"
	PlaceholderID       = "{id}"
)

var (
	placeholderRE  = regexp.MustCompile(`\{[^{}]*\}`)
	envRefRE       = regexp.MustCompile(`^\$[A-Za-z_][A-Za-z0-9_]*$`)
	envNameRE      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	flagPromptRE   = regexp.MustCompile("^" + regexp.QuoteMeta(PromptFlagPref) + `\S+$`)
	verifiedRE     = regexp.MustCompile(`^[0-9]+(\.[0-9]+)*$`)
	metaIconRE     = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
	metaHomepageRE = regexp.MustCompile(`^https?://\S+$`)
)

// IsEnvRef reports whether an env value is a $NAME reference.
func IsEnvRef(val string) bool { return envRefRE.MatchString(val) }

// IsEnvToggle reports whether an env value is one of the four closed boolean
// toggle literals ("0", "1", "true", "false"), non-secret by construction.
func IsEnvToggle(val string) bool {
	switch val {
	case "0", "1", "true", "false":
		return true
	}
	return false
}

func knownPlaceholder(p string) bool {
	switch p {
	case PlaceholderModel, PlaceholderEffort, PlaceholderDir, PlaceholderRole, PlaceholderApproval:
		return true
	}
	return false
}

// decode parses one definition file strictly: unknown keys are errors.
func decode(data []byte) (raw, error) {
	var r raw
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&r); err != nil && !errors.Is(err, io.EOF) {
		return raw{}, fmt.Errorf("invalid YAML: %s", oneLine(err.Error()))
	}
	return r, nil
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(s, "\n", "; ")), " ")
}

// validate checks everything a single file can be checked for on its own.
// start is only required here when the file extends nothing; flatten checks
// the merged result.
func (r raw) validate() error {
	if r.Extends != "" && !roles.ValidName(r.Extends) {
		return fmt.Errorf("extends %q is not a valid CLI name", r.Extends)
	}
	if r.Extends == "" && len(r.Start) == 0 {
		return errors.New("start is required and must not be empty")
	}
	if err := checkPlaceholders("start", r.Start); err != nil {
		return err
	}
	if err := checkPlaceholders("run", r.Run); err != nil {
		return err
	}
	if err := checkApproval(r.Approval); err != nil {
		return err
	}
	if err := checkPrompt(r.Prompt); err != nil {
		return err
	}
	if err := checkDiscover(r.Discover); err != nil {
		return err
	}
	if err := checkProcess(r.Process); err != nil {
		return err
	}
	if err := checkMeta(r.Meta); err != nil {
		return err
	}
	if err := checkHome(r.Home); err != nil {
		return err
	}
	if err := checkInstructions(r.Instructions); err != nil {
		return err
	}
	if err := checkCommands(r.Commands); err != nil {
		return err
	}
	if err := checkSkills(r.Skills); err != nil {
		return err
	}
	if err := checkScreen(r.Screen); err != nil {
		return err
	}
	// chat.id's presence is checked after flatten (a child may inherit it);
	// every other structural rule holds for one file on its own.
	if err := checkChatShape(r.Chat.chat()); err != nil {
		return err
	}
	if err := checkRawEvents(r.Events); err != nil {
		return err
	}
	if err := checkMCP(r.MCP); err != nil {
		return err
	}
	if err := checkACP(r.ACP); err != nil {
		return err
	}
	if err := checkAuth(r.Auth); err != nil {
		return err
	}
	if err := checkInstall(r.Install); err != nil {
		return err
	}
	if err := checkQuota(r.Quota); err != nil {
		return err
	}
	if err := checkStartPrompt(r.StartPrompt); err != nil {
		return err
	}
	if r.Verified != "" && !verifiedRE.MatchString(r.Verified) {
		return fmt.Errorf("verified %q must be a dotted numeric version", r.Verified)
	}
	for role := range r.Roles {
		if !roles.ValidName(role) {
			return fmt.Errorf("roles: %q is not a valid role name", role)
		}
	}
	// An arbitrary literal value may be a secret, so only $NAME references and
	// the closed four-value boolean toggle set are accepted; on failure only the
	// key is named and the value is never echoed.
	for key, val := range r.Env {
		if !IsEnvRef(val) && !IsEnvToggle(val) {
			return fmt.Errorf("env %q must be a $NAME reference or boolean toggle (\"0\", \"1\", \"true\", \"false\"), not a literal value", key)
		}
	}
	return nil
}

func checkPlaceholders(field string, argv []string) error {
	for _, a := range argv {
		if strings.Contains(a, PlaceholderApproval) && a != PlaceholderApproval {
			return fmt.Errorf("%s: {approval} must be its own argument element", field)
		}
		for _, p := range placeholderRE.FindAllString(a, -1) {
			if !knownPlaceholder(p) {
				return fmt.Errorf("%s: unknown placeholder %s (allowed: {model}, {effort}, {dir}, {role}, {approval})", field, p)
			}
		}
	}
	return nil
}

func checkApproval(a *Approval) error {
	if a == nil {
		return nil
	}
	if len(a.Modes) == 0 {
		return errors.New("approval.modes must define at least one mode")
	}
	for mode, args := range a.Modes {
		if !slices.Contains(ApprovalModes, mode) {
			return fmt.Errorf("approval.modes: %q is not a known mode (known: %s)", mode, strings.Join(ApprovalModes, ", "))
		}
		for i, arg := range args {
			if arg == "" {
				return fmt.Errorf("approval.modes.%s[%d] must not be empty", mode, i)
			}
			if p := placeholderRE.FindString(arg); p != "" {
				return fmt.Errorf("approval.modes.%s: %s is not allowed (approval.modes takes no placeholders)", mode, p)
			}
		}
	}
	if a.Default != "" {
		if !slices.Contains(ApprovalModes, a.Default) {
			return fmt.Errorf("approval.default: %q is not a known mode (known: %s)", a.Default, strings.Join(ApprovalModes, ", "))
		}
		if _, ok := a.Modes[a.Default]; !ok {
			return fmt.Errorf("approval.default %q is not defined in approval.modes", a.Default)
		}
	} else if _, ok := a.Modes[ApprovalBypass]; !ok {
		return errors.New("approval.default is required when bypass is not in approval.modes")
	}
	return nil
}

// checkProcess validates the process facts a definition may carry: the PATH
// executable, the names the running process reports, the interpreter it runs
// under as a script, and the argv that prints its version.
func checkProcess(p *rawProcess) error {
	if p == nil {
		return nil
	}
	if p.Binary == "" || strings.Contains(p.Binary, "/") {
		return errors.New("process.binary is required and must be a bare executable name with no slash")
	}
	for _, comm := range p.Comm {
		if !validProcessName(comm) {
			return fmt.Errorf("process.comm %q must be a non-empty name with no slash or whitespace", comm)
		}
	}
	if p.Host != nil && !validProcessName(*p.Host) {
		return fmt.Errorf("process.host %q must be a non-empty name with no slash or whitespace", *p.Host)
	}
	if p.Version != nil {
		return checkArgvCommand("process.version", p.Version)
	}
	return nil
}

// validProcessName accepts a single process name: no slash, no whitespace.
func validProcessName(name string) bool {
	return name != "" && !strings.Contains(name, "/") && strings.IndexFunc(name, unicode.IsSpace) < 0
}

// envDirRE matches a ${NAME:-default} prefix. It is the only environment form
// a skills.dirs entry may use.
var envDirRE = regexp.MustCompile(`^\$\{([A-Za-z_][A-Za-z0-9_]*):-(.*?)\}`)

// checkSkills validates the two skills scopes: user directories in the
// expansion grammar, and project directories relative to a repository root.
func checkSkills(s *Skills) error {
	if s == nil {
		return nil
	}
	for _, entry := range s.Dirs {
		if !validSkillDir(entry) {
			return fmt.Errorf("skills.dirs %q must be ~, a ~/ or / path, or ${NAME:-default} with a ~/-, /- or ~-default", entry)
		}
	}
	for _, entry := range s.Project {
		if !validSkillProject(entry) {
			return fmt.Errorf("skills.project %q must be relative: no leading / or ~, no .. segment and no $", entry)
		}
	}
	return nil
}

// validSkillDir accepts one of the three forms, and nothing after it may hold
// another `$`: the single leading ${NAME:-default} is the only environment
// form a user skill directory may use.
func validSkillDir(entry string) bool {
	switch {
	case entry == "~":
		return true
	case strings.HasPrefix(entry, "~/"), strings.HasPrefix(entry, "/"):
		return !strings.Contains(entry, "$")
	}
	m := envDirRE.FindStringSubmatch(entry)
	if m == nil {
		return false
	}
	def := m[2]
	if strings.Contains(def, "$") {
		return false
	}
	if def != "~" && !strings.HasPrefix(def, "~/") && !strings.HasPrefix(def, "/") {
		return false
	}
	return !strings.Contains(entry[len(m[0]):], "$")
}

func validSkillProject(entry string) bool {
	if entry == "" || strings.HasPrefix(entry, "/") || strings.HasPrefix(entry, "~") || strings.Contains(entry, "$") {
		return false
	}
	return !hasDotDotSegment(entry)
}

func hasDotDotSegment(p string) bool {
	for _, segment := range strings.Split(p, "/") {
		if segment == ".." {
			return true
		}
	}
	return false
}

// validUserPath matches validSkillDir and additionally forbids any .. segment
// in both the ${NAME:-default} default value and any trailing path suffix.
func validUserPath(entry string) bool {
	if !validSkillDir(entry) {
		return false
	}
	if m := envDirRE.FindStringSubmatch(entry); m != nil {
		return !hasDotDotSegment(m[2]) && !hasDotDotSegment(entry[len(m[0]):])
	}
	return !hasDotDotSegment(entry)
}

func validHomeDefault(p string) bool {
	if p == "~" {
		return true
	}
	if !strings.HasPrefix(p, "~/") && !strings.HasPrefix(p, "/") {
		return false
	}
	return !strings.Contains(p, "$") && !hasDotDotSegment(p)
}

func checkMeta(m *Meta) error {
	if m == nil {
		return nil
	}
	if m.Icon != "" && !metaIconRE.MatchString(m.Icon) {
		return fmt.Errorf("meta.icon %q must match ^[a-z0-9][a-z0-9-]{0,31}$", m.Icon)
	}
	if m.Homepage != "" && !metaHomepageRE.MatchString(m.Homepage) {
		return fmt.Errorf("meta.homepage %q must be an http(s) URL with no whitespace", m.Homepage)
	}
	return nil
}

func checkHome(h *Home) error {
	if h == nil {
		return nil
	}
	if h.Env != "" && !envNameRE.MatchString(h.Env) {
		return fmt.Errorf("home.env %q must be a bare environment variable name", h.Env)
	}
	if !validHomeDefault(h.Default) {
		return fmt.Errorf("home.default %q must be ~, a ~/ or / path with no $ and no .. segment", h.Default)
	}
	return nil
}

func checkInstructions(inst *Instructions) error {
	if inst == nil {
		return nil
	}
	for _, entry := range inst.User {
		if !validUserPath(entry) {
			return fmt.Errorf("instructions.user %q must be ~, a ~/ or / path, or ${NAME:-default} with no .. segment", entry)
		}
	}
	for _, entry := range inst.Project {
		if !validSkillProject(entry) {
			return fmt.Errorf("instructions.project %q must be relative: no leading / or ~, no .. segment and no $", entry)
		}
	}
	return nil
}

func checkCommands(c *Commands) error {
	if c == nil {
		return nil
	}
	for _, entry := range c.Dirs {
		if !validUserPath(entry) {
			return fmt.Errorf("commands.dirs %q must be ~, a ~/ or / path, or ${NAME:-default} with no .. segment", entry)
		}
	}
	for _, entry := range c.Project {
		if !validSkillProject(entry) {
			return fmt.Errorf("commands.project %q must be relative: no leading / or ~, no .. segment and no $", entry)
		}
	}
	return nil
}

func checkAuth(a *Auth) error {
	if a == nil {
		return nil
	}
	if a.Check != nil {
		for _, f := range a.Check.Files {
			if !validUserPath(f) {
				return fmt.Errorf("auth.check.files %q must be ~, a ~/ or / path, or ${NAME:-default} with no .. segment", f)
			}
		}
		for _, name := range a.Check.Env {
			if !envNameRE.MatchString(name) {
				return fmt.Errorf("auth.check.env entry must be a bare environment variable name")
			}
		}
		if a.Check.Argv != nil {
			if err := checkArgvCommand("auth.check.argv", a.Check.Argv); err != nil {
				return err
			}
		}
	}
	if a.Login != nil {
		if err := checkArgvCommand("auth.login", a.Login); err != nil {
			return err
		}
	}
	return nil
}

func checkInstall(inst *Install) error {
	if inst == nil {
		return nil
	}
	if len(inst.Methods) == 0 && inst.ACPAdapter == nil {
		return errors.New("install must define methods or acp_adapter")
	}
	if len(inst.Methods) > 0 {
		if err := checkInstallMethods("install.methods", inst.Methods); err != nil {
			return err
		}
	}
	if inst.ACPAdapter != nil {
		if !validProcessName(inst.ACPAdapter.Binary) {
			return errors.New("install.acp_adapter.binary is required and must be a bare executable name with no slash or whitespace")
		}
		if len(inst.ACPAdapter.Methods) == 0 {
			return errors.New("install.acp_adapter.methods must define at least one method")
		}
		if err := checkInstallMethods("install.acp_adapter.methods", inst.ACPAdapter.Methods); err != nil {
			return err
		}
	}
	return nil
}

func checkInstallMethods(field string, methods []InstallMethod) error {
	seen := make(map[string]bool, len(methods))
	for i, m := range methods {
		if !slices.Contains(InstallManagers, m.Manager) {
			return fmt.Errorf("%s[%d].manager: %q is not a known manager (known: %s)", field, i, m.Manager, strings.Join(InstallManagers, ", "))
		}
		if seen[m.Manager] {
			return fmt.Errorf("%s[%d]: duplicate manager %q", field, i, m.Manager)
		}
		seen[m.Manager] = true
		if m.Check != nil {
			if err := checkInstallArgv(fmt.Sprintf("%s[%d].check", field, i), m.Check); err != nil {
				return err
			}
		}
		if m.Install != nil {
			if err := checkInstallArgv(fmt.Sprintf("%s[%d].install", field, i), m.Install); err != nil {
				return err
			}
		}
		if m.Upgrade != nil {
			if err := checkInstallArgv(fmt.Sprintf("%s[%d].upgrade", field, i), m.Upgrade); err != nil {
				return err
			}
		}
		if len(m.Install) == 0 && len(m.Upgrade) == 0 {
			return fmt.Errorf("%s[%d]: at least one of install or upgrade is required", field, i)
		}
	}
	return nil
}

func checkInstallArgv(field string, argv []string) error {
	if err := checkArgvCommand(field, argv); err != nil {
		return err
	}
	return checkNonEmpty(field, argv)
}

// The valid screen.layouts[].frame values.
var validScreenFrames = []string{"divider", "box", "opencode", "codex", "side-border", "glyph"}

// checkScreen validates the screen patterns. Chip patterns must compile as
// RE2 regular expressions; an error names the field and its index.
func checkScreen(s *Screen) error {
	if s == nil {
		return nil
	}
	if err := checkNonEmpty("screen.composer", s.Composer); err != nil {
		return err
	}
	if err := checkNonEmpty("screen.dialogs", s.Dialogs); err != nil {
		return err
	}
	if err := checkNonEmpty("screen.popups", s.Popups); err != nil {
		return err
	}
	for i, l := range s.Layouts {
		if err := checkScreenLayout(i, l); err != nil {
			return err
		}
	}
	for i, w := range s.Walls {
		if w.Kind == "" || w.Text == "" {
			return fmt.Errorf("screen.walls[%d]: kind and text must not be empty", i)
		}
		if !roles.ValidName(w.Kind) {
			return fmt.Errorf("screen.walls[%d]: %q is not a valid wall kind", i, w.Kind)
		}
	}
	for _, group := range []struct {
		field string
		chips []string
	}{
		{"screen.paste_chips", s.PasteChips},
		{"screen.image_chips", s.ImageChips},
	} {
		for i, pattern := range group.chips {
			if _, err := regexp.Compile(pattern); err != nil {
				return fmt.Errorf("%s[%d]: %v", group.field, i, err)
			}
		}
	}
	return nil
}

func checkScreenLayout(i int, l ScreenLayout) error {
	if !slices.Contains(validScreenFrames, l.Frame) {
		return fmt.Errorf("screen.layouts[%d].frame: %q is not a valid frame (%s)", i, l.Frame, strings.Join(validScreenFrames, ", "))
	}
	if l.Glyph != "" && utf8.RuneCountInString(l.Glyph) != 1 {
		return fmt.Errorf("screen.layouts[%d].glyph: must be a single character", i)
	}
	switch l.Frame {
	case "codex", "side-border", "glyph":
		if l.Glyph == "" {
			return fmt.Errorf("screen.layouts[%d].glyph: required for frame %q", i, l.Frame)
		}
	}
	if l.Indent < 0 {
		return fmt.Errorf("screen.layouts[%d].indent: must not be negative", i)
	}
	if l.WrapMargin < 0 {
		return fmt.Errorf("screen.layouts[%d].wrap_margin: must not be negative", i)
	}
	if len(l.PlaceholderRGB) != 0 {
		if len(l.PlaceholderRGB) != 3 {
			return fmt.Errorf("screen.layouts[%d].placeholder_rgb: must have 3 elements", i)
		}
		for _, c := range l.PlaceholderRGB {
			if c < 0 || c > 255 {
				return fmt.Errorf("screen.layouts[%d].placeholder_rgb: channel %d out of range 0..255", i, c)
			}
		}
	}
	return nil
}

func checkNonEmpty(field string, values []string) error {
	for i, v := range values {
		if v == "" {
			return fmt.Errorf("%s[%d] must not be empty", field, i)
		}
	}
	return nil
}

// The built-in chat readers a definition may name.
const (
	ChatReaderAgy      = "agy"
	ChatReaderClaude   = "claude"
	ChatReaderCodex    = "codex"
	ChatReaderCopilot  = "copilot"
	ChatReaderGemini   = "gemini"
	ChatReaderKimi     = "kimi"
	ChatReaderOpencode = "opencode"
	ChatReaderPi       = "pi"
)

// ChatLocateReaders lists the readers chat.locate may name, in the order
// error messages print them.
var ChatLocateReaders = []string{ChatReaderAgy, ChatReaderClaude, ChatReaderCodex, ChatReaderCopilot, ChatReaderGemini, ChatReaderKimi, ChatReaderPi}

// ChatLiveReaders lists the readers chat.live may name.
var ChatLiveReaders = []string{ChatReaderClaude}

// ChatExportReaders lists the readers chat.export may name.
var ChatExportReaders = []string{ChatReaderAgy, ChatReaderClaude, ChatReaderCodex, ChatReaderCopilot, ChatReaderKimi, ChatReaderOpencode, ChatReaderPi}

// ChatImportReaders lists the readers chat.import may name.
var ChatImportReaders = []string{ChatReaderClaude, ChatReaderCodex, ChatReaderCopilot, ChatReaderPi}

// checkChatShape validates a chat's structure. It does not require chat.id;
// the merged definition must set one when any other key is present.
func checkChatShape(c *Chat) error {
	if c == nil {
		return nil
	}
	if c.ID != "" {
		if _, err := compileChatID(c.ID); err != nil {
			return fmt.Errorf("chat.id: %v", err)
		}
	}
	if c.Locate != nil {
		if (c.Locate.Reader == "") == (c.Locate.Export == nil) {
			return errors.New("chat.locate must set exactly one of reader or export")
		}
		if c.Locate.Reader != "" && !slices.Contains(ChatLocateReaders, c.Locate.Reader) {
			return fmt.Errorf("chat.locate.reader %q is not a known reader (known: %s)", c.Locate.Reader, strings.Join(ChatLocateReaders, ", "))
		}
		if c.Locate.Export != nil {
			if err := checkChatArgv("chat.locate.export", c.Locate.Export); err != nil {
				return err
			}
		}
	}
	if c.Live != nil && !slices.Contains(ChatLiveReaders, c.Live.Reader) {
		return fmt.Errorf("chat.live.reader %q is not a known reader (known: %s)", c.Live.Reader, strings.Join(ChatLiveReaders, ", "))
	}
	if c.Export != nil && !slices.Contains(ChatExportReaders, c.Export.Reader) {
		return fmt.Errorf("chat.export.reader %q is not a known reader (known: %s)", c.Export.Reader, strings.Join(ChatExportReaders, ", "))
	}
	if c.Import != nil && !slices.Contains(ChatImportReaders, c.Import.Reader) {
		return fmt.Errorf("chat.import.reader %q is not a known reader (known: %s)", c.Import.Reader, strings.Join(ChatImportReaders, ", "))
	}
	if c.Resume != nil {
		if err := checkChatArgv("chat.resume", c.Resume); err != nil {
			return err
		}
	}
	if c.Fork != nil {
		if err := checkChatArgv("chat.fork", c.Fork); err != nil {
			return err
		}
	}
	return nil
}

// compileChatID compiles a chat-id grammar into a full-string match. The
// whole expression is wrapped in ^(?:…)$ — an alternation anchored on
// opposite ends (^a|b$) must not admit partial ids, so the wrap is not
// conditional on the first and last characters.
func compileChatID(pattern string) (*regexp.Regexp, error) {
	anchored := "^(?:" + pattern + ")$"
	re, err := regexp.Compile(anchored)
	if err != nil {
		return nil, fmt.Errorf("%q is not a valid RE2 pattern: %v", pattern, err)
	}
	return re, nil
}

// checkChatArgv validates a chat argv: a command that contains {id} and no
// other placeholder.
func checkChatArgv(field string, argv []string) error {
	if len(argv) == 0 || argv[0] == "" {
		return fmt.Errorf("%s must be a command: a non-empty list whose first element is not empty", field)
	}
	found := false
	for _, a := range argv {
		for _, p := range placeholderRE.FindAllString(a, -1) {
			if p != PlaceholderID {
				return fmt.Errorf("%s: %s is not allowed (only {id})", field, p)
			}
			found = true
		}
	}
	if !found {
		return fmt.Errorf("%s must contain {id}", field)
	}
	return nil
}

func checkStartPrompt(p string) error {
	switch {
	case p == "", p == PromptArgument, flagPromptRE.MatchString(p):
		return nil
	}
	return fmt.Errorf("start_prompt %q must be argument or flag:<name>", p)
}

func checkPrompt(p string) error {
	switch {
	case p == "", p == PromptStdin, p == PromptArgument, flagPromptRE.MatchString(p):
		return nil
	}
	return fmt.Errorf("prompt %q must be stdin, argument or flag:<name>", p)
}

// The built-in discovery readers a definition's `discover.reader` may name.
const (
	ReaderACP    = "acp"
	ReaderAgy    = "agy"
	ReaderClaude = "claude"
	ReaderCodex  = "codex"
	ReaderKimi   = "kimi"
	ReaderPi     = "pi"
)

// Readers lists the known readers, in the order error messages name them.
var Readers = []string{ReaderACP, ReaderAgy, ReaderClaude, ReaderCodex, ReaderKimi, ReaderPi}

// checkDiscover validates one `discover` value: exactly one of a known reader
// or a command, with no placeholders in the command. An empty value (`{}`) is
// valid and means no discovery.
func checkDiscover(d *Discover) error {
	if d == nil {
		return nil
	}
	if d.Reader != "" && d.Argv != nil {
		return errors.New("discover must set reader or argv, not both")
	}
	if d.Reader != "" && !slices.Contains(Readers, d.Reader) {
		return fmt.Errorf("discover.reader %q is not a known reader (known: %s)", d.Reader, strings.Join(Readers, ", "))
	}
	if d.Argv == nil {
		return nil
	}
	return checkArgvCommand("discover.argv", d.Argv)
}

func checkQuota(q *Quota) error {
	if q == nil {
		return nil
	}
	if (q.Reader == "") == (q.Argv == nil) {
		return errors.New("quota must set exactly one of reader or argv")
	}
	if q.Reader != "" {
		if !slices.Contains(QuotaReaders, q.Reader) {
			return fmt.Errorf("quota.reader %q is not a known reader (known: %s)", q.Reader, strings.Join(QuotaReaders, ", "))
		}
		return nil
	}
	if err := checkArgvCommand("quota.argv", q.Argv); err != nil {
		return err
	}
	return checkNonEmpty("quota.argv", q.Argv)
}

// checkArgvCommand validates a command list that takes no placeholders. The
// field name leads every message, so each caller keeps its own diagnosis.
func checkArgvCommand(field string, argv []string) error {
	if len(argv) == 0 || argv[0] == "" {
		return fmt.Errorf("%s must be a command: a non-empty list whose first element is not empty", field)
	}
	for _, a := range argv {
		if p := placeholderRE.FindString(a); p != "" {
			return fmt.Errorf("%s: %s is not allowed (%s takes no placeholders)", field, p, field)
		}
	}
	return nil
}
