// Package render formats gig's human (non-JSON) output.
package render

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/mattn/go-runewidth"
	"gopkg.in/yaml.v3"

	"github.com/sahil87/gig/internal/aliases"
	"github.com/sahil87/gig/internal/auth"
	"github.com/sahil87/gig/internal/chats"
	"github.com/sahil87/gig/internal/clis"
	"github.com/sahil87/gig/internal/config"
	"github.com/sahil87/gig/internal/doctor"
	"github.com/sahil87/gig/internal/events"
	"github.com/sahil87/gig/internal/hooks"
	"github.com/sahil87/gig/internal/install"
	"github.com/sahil87/gig/internal/presets"
	"github.com/sahil87/gig/internal/quota"
	"github.com/sahil87/gig/internal/resolve"
	"github.com/sahil87/gig/internal/roles"
)

// ColumnGap is the padding between aligned columns.
const ColumnGap = 3

const (
	labelConfigRoot       = "config root"
	labelWorkingDirectory = "working directory"
	labelModelCache       = "model cache"
	labelHere             = "Here"
)

// Source labels shown in the last column of `gig who`.
const (
	labelShipped      = "shipped"
	labelRegistered   = "registered"
	labelUnregistered = "unregistered"
	labelBuiltIn      = "built-in"
	labelFlagPreset   = "--preset"
	labelConfig       = "config"
	labelRepoPrefix   = "repo "
	labelHookPrefix   = "hook "
	defaultMark       = "*"
	labelCLIDefault   = "cli default"
	labelNoHeadless   = "(CLI has no headless form)"
	emptyValue        = "-"
)

var shellSafeRE = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)

// Quote shell-quotes one argument for display, so a printed command can be
// pasted into a shell.
func Quote(arg string) string {
	if shellSafeRE.MatchString(arg) {
		return arg
	}
	return singleQuote(arg)
}

func singleQuote(arg string) string {
	return "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
}

// QuoteArgv shell-quotes and joins an argument list.
func QuoteArgv(argv []string) string {
	parts := make([]string, len(argv))
	for i, a := range argv {
		parts[i] = Quote(a)
	}
	return strings.Join(parts, " ")
}

// QuoteTerminalArg keeps literal control bytes out of a runnable shell
// command. The uncommon argument with controls uses shell dollar quoting.
func QuoteTerminalArg(arg string) string {
	if EscapeCell(arg) == arg {
		if strings.HasPrefix(arg, "=") {
			return singleQuote(arg) // zsh expands =name to the executable's path
		}
		return Quote(arg)
	}
	var quoted strings.Builder
	quoted.WriteString("$'")
	for _, r := range arg {
		switch {
		case r == '\\' || r == '\'':
			quoted.WriteByte('\\')
			quoted.WriteRune(r)
		case terminalControl(r):
			for _, b := range []byte(string(r)) {
				fmt.Fprintf(&quoted, `\%03o`, b)
			}
		default:
			quoted.WriteRune(r)
		}
	}
	quoted.WriteByte('\'')
	return quoted.String()
}

// Who renders a decision as aligned columns: field, value, source.
func Who(d resolve.Decision) string {
	cliName := "cli " + d.CLI
	rows := [][3]string{
		{"role", d.Role, roleLabel(d)},
		{"preset", d.Preset, PresetLabel(d.Origin)},
		{"cli", d.CLI, originLabel(d.Origin.CLI, d.Preset, cliName, "--cli")},
		{"model", orDash(d.Model), originLabel(d.Origin.Model, d.Preset, cliName, "--model")},
		{"effort", orDash(d.Effort), originLabel(d.Origin.Effort, d.Preset, cliName, "--effort")},
		{"prompt", d.Command.Prompt, cliName},
	}
	if d.Approval != "" {
		rows = append(rows, [3]string{"approval", d.Approval, originLabel(d.Origin.Approval, d.Preset, cliName, "--approval")})
	}
	if d.Chat != "" {
		rows = append(rows, [3]string{"chat", d.Chat, ""})
	}
	fieldW, valueW := 0, 0
	for _, r := range rows {
		fieldW, valueW = max(fieldW, len(r[0])), max(valueW, len(r[1]))
	}
	fieldW += ColumnGap
	valueW += ColumnGap

	var b strings.Builder
	for _, r := range rows {
		fmt.Fprintf(&b, "%-*s%-*s%s\n", fieldW, r[0], valueW, r[1], r[2])
	}
	fmt.Fprintf(&b, "%-*s%s\n", fieldW, "start", QuoteArgv(d.Command.Start))
	if len(d.Command.Run) == 0 {
		fmt.Fprintf(&b, "%-*s%-*s%s\n", fieldW, "run", valueW, emptyValue, labelNoHeadless)
	} else {
		fmt.Fprintf(&b, "%-*s%s\n", fieldW, "run", QuoteArgv(d.Command.Run))
	}
	return b.String()
}

// Roster renders one row per decision in the given order. The ROLE cell shows
// the role followed by its effective aliases in parentheses, sorted.
func Roster(decisions []resolve.Decision, roleAliases map[string][]string) string {
	rows := make([][]string, len(decisions))
	for i, d := range decisions {
		role := d.Role
		if names := roleAliases[d.Role]; len(names) > 0 {
			role = fmt.Sprintf("%s (%s)", role, strings.Join(names, ", "))
		}
		row := []string{role, d.CLI, orDash(d.Model), orDash(d.Effort), d.Preset, PresetLabel(d.Origin)}
		for col, cell := range row {
			row[col] = EscapeCell(cell)
		}
		rows[i] = row
	}
	return columns([]string{"ROLE", "CLI", "MODEL", "EFFORT", "PRESET", "SOURCE"}, rows)
}

// EscapeCell keeps line breaks and terminal controls visible on one line.
func EscapeCell(cell string) string {
	var escaped strings.Builder
	start := 0
	for i, r := range cell {
		if !terminalControl(r) {
			continue
		}
		escaped.WriteString(cell[start:i])
		switch r {
		case '\n':
			escaped.WriteString(`\n`)
		case '\r':
			escaped.WriteString(`\r`)
		case '\t':
			escaped.WriteString(`\t`)
		case '\u2028', '\u2029':
			fmt.Fprintf(&escaped, `\u%04x`, r)
		default:
			fmt.Fprintf(&escaped, `\x%02x`, r)
		}
		start = i + utf8.RuneLen(r)
	}
	if start == 0 {
		return cell
	}
	escaped.WriteString(cell[start:])
	return escaped.String()
}

func terminalControl(r rune) bool {
	return unicode.IsControl(r) || r == '\u2028' || r == '\u2029'
}

// roleLabel says whether the role is shipped, registered by a tool, or
// neither.
func roleLabel(d resolve.Decision) string {
	switch {
	case roles.IsShipped(d.Role):
		return labelShipped
	case d.Registered:
		return labelRegistered
	}
	return labelUnregistered
}

// PresetLabel says where the selected preset was named: the SOURCE label of
// the roster, the menu and gig who, and the hook line of gig doctor.
func PresetLabel(o resolve.Origin) string {
	switch o.Preset {
	case resolve.OriginFlag:
		return labelFlagPreset
	case resolve.OriginHook:
		if o.PresetDetail != "" {
			return fmt.Sprintf("%s%s (%s)", labelHookPrefix, o.PresetHook, o.PresetDetail)
		}
		return labelHookPrefix + o.PresetHook
	case resolve.OriginConfig:
		return labelConfig
	case resolve.OriginRepo:
		return labelRepoPrefix + o.PresetPath
	}
	return labelBuiltIn
}

func orDash(s string) string {
	if s == "" {
		return emptyValue
	}
	return s
}

// originLabel turns the layer that supplied a field into its source label.
func originLabel(layer, preset, cliName, flag string) string {
	switch layer {
	case resolve.LayerFlag:
		return flag
	case resolve.LayerPreset:
		return "preset " + preset
	case resolve.LayerCLI:
		return cliName
	}
	// No layer set it: for the CLI itself that is the fallback default, for
	// model and effort it is the CLI's own default.
	return labelCLIDefault
}

// CLIList renders `gig clis` as aligned columns with installation status.
func CLIList(defs []clis.Summary) string {
	rows := make([][]string, len(defs))
	for i, d := range defs {
		installed := "no"
		if d.Installed {
			installed = "yes"
		}
		rows[i] = []string{d.Name, d.Source, installed, d.Description}
	}
	return columns([]string{"NAME", "SOURCE", "INSTALLED", "DESCRIPTION"}, rows)
}

// CLIInstallDryRun renders `gig clis install|upgrade --dry-run` as a
// shell-quoted command line.
func CLIInstallDryRun(res install.Result) string {
	return QuoteArgv(res.Argv) + "\n"
}

// SkillDirs renders `gig skills dirs` as aligned CLI / SCOPE / DIR columns
// under a header row: user rows first, then project rows, per CLI.
// ChatList renders `gig chat ls` rows. A truncated list ends with a sentence
// that says so, so nothing is cut silently.
func ChatList(rows []chats.Row, truncated bool, limit int) string {
	table := make([][]string, len(rows))
	for i, row := range rows {
		cwd, live := emptyValue, emptyValue
		if row.Cwd != nil {
			cwd = EscapeCell(*row.Cwd)
		}
		if row.Live != nil {
			if *row.Live {
				live = "yes"
			} else {
				live = "no"
			}
		}
		table[i] = []string{EscapeCell(row.Chat), row.Modified, live, cwd, EscapeCell(row.Path)}
	}
	out := columns([]string{"CHAT", "MODIFIED", "LIVE", "CWD", "PATH"}, table)
	if truncated {
		out += fmt.Sprintf("showing the %d most recent chats; raise --limit to see more\n", limit)
	}
	return out
}

// ChatStats renders `gig chat stats`: line 1 holds the latest turn's context
// occupancy, and when cumulative session stats are available, line 2 summarizes
// session-wide turns, tokens, duration and estimated cost. Fields from a
// transcript are escaped like any other cell.
func ChatStats(s chats.Stats) string {
	used := strconv.Itoa(s.UsedTokens)
	if s.CapacityTokens != nil && *s.CapacityTokens > 0 {
		used += fmt.Sprintf("/%d (%.1f%%)", *s.CapacityTokens, float64(s.UsedTokens)/float64(*s.CapacityTokens)*100)
	}
	parts := []string{EscapeCell(s.Chat), used}
	if s.OutputTokens != nil {
		parts = append(parts, fmt.Sprintf("out=%d", *s.OutputTokens))
	}
	if s.Model != nil {
		parts = append(parts, "model="+EscapeCell(*s.Model))
	}
	if s.Effort != nil {
		parts = append(parts, "effort="+EscapeCell(*s.Effort))
	}
	if s.TPS != nil {
		parts = append(parts, "tps="+strconv.FormatFloat(*s.TPS, 'f', -1, 64))
	}
	parts = append(parts, EscapeCell(s.ObservedAt))
	line1 := strings.Join(parts, "  ")
	if s.Session == nil {
		return line1
	}
	return line1 + "\n" + formatSessionStats(s.Session)
}

func formatSessionStats(sess *chats.SessionStats) string {
	parts := []string{
		"session",
		fmt.Sprintf("turns=%d", sess.Turns),
		fmt.Sprintf("in=%d", sess.InputTokens),
		fmt.Sprintf("out=%d", sess.OutputTokens),
	}
	if sess.CacheReadTokens > 0 {
		parts = append(parts, fmt.Sprintf("cache_read=%d", sess.CacheReadTokens))
	}
	if sess.CacheWriteTokens > 0 {
		parts = append(parts, fmt.Sprintf("cache_write=%d", sess.CacheWriteTokens))
	}
	if sess.DurationMs != nil {
		parts = append(parts, "duration="+formatDurationMs(*sess.DurationMs))
	}
	if sess.EstimatedCostUSD != nil {
		parts = append(parts, "cost="+formatCostUSD(*sess.EstimatedCostUSD))
	}
	return strings.Join(parts, "  ")
}

func formatDurationMs(ms int64) string {
	if ms < 1000 {
		return fmt.Sprintf("%dms", ms)
	}
	sec := int64(math.Round(float64(ms) / 1000))
	return (time.Duration(sec) * time.Second).String()
}

func formatCostUSD(v float64) string {
	if v > 0 && v < 0.01 {
		return fmt.Sprintf("$%.4f", v)
	}
	return fmt.Sprintf("$%.2f", v)
}

// ChatExport renders `gig chat export`: one line with the snapshot id, path,
// and optional archive path.
func ChatExport(res chats.ExportResult) string {
	if res.Archive != nil {
		return fmt.Sprintf("%s  %s  (%s)\n", EscapeCell(res.ID), EscapeCell(res.Path), EscapeCell(*res.Archive))
	}
	return fmt.Sprintf("%s  %s\n", EscapeCell(res.ID), EscapeCell(res.Path))
}

// ChatExportList renders `gig chat export ls` as aligned columns.
func ChatExportList(rows []chats.ExportListRow) string {
	table := make([][]string, len(rows))
	for i, r := range rows {
		native := "no"
		if r.HasNative {
			native = "yes"
		}
		summary := "no"
		if r.HasSummary {
			summary = "yes"
		}
		redacted := "no"
		if r.Redacted {
			redacted = "yes"
		}
		origin := r.Origin.CLI + ":" + r.Origin.ID
		table[i] = []string{
			EscapeCell(r.ID),
			EscapeCell(origin),
			strconv.Itoa(r.TurnCount),
			native,
			summary,
			redacted,
			EscapeCell(r.ExportedAt),
			EscapeCell(r.Path),
		}
	}
	return columns([]string{"ID", "ORIGIN", "TURNS", "NATIVE", "SUMMARY", "REDACTED", "EXPORTED", "PATH"}, table)
}

// ChatExportShow renders `gig chat export show` metadata and paths without
// dumping conversation text.
func ChatExportShow(res chats.ExportShowResult) string {
	rows := [][]string{
		{"id", EscapeCell(res.ID)},
		{"origin", EscapeCell(res.Origin.CLI + ":" + res.Origin.ID)},
		{"exported_at", EscapeCell(res.ExportedAt)},
		{"turns", strconv.Itoa(res.TurnCount)},
		{"digest", EscapeCell(res.Digest)},
		{"redacted", strconv.FormatBool(res.Redacted)},
		{"path", EscapeCell(res.Path)},
		{"transcript", EscapeCell(res.Transcript)},
	}
	if res.Parent != nil {
		rows = append(rows, []string{"parent", EscapeCell(*res.Parent)})
	}
	if res.Origin.Cwd != "" {
		rows = append(rows, []string{"cwd", EscapeCell(res.Origin.Cwd)})
	}
	if res.Origin.Model != "" {
		rows = append(rows, []string{"model", EscapeCell(res.Origin.Model)})
	}
	if res.SummaryPath != nil {
		rows = append(rows, []string{"summary", EscapeCell(*res.SummaryPath)})
	}
	if res.NativeDir != nil {
		rows = append(rows, []string{"native_dir", EscapeCell(*res.NativeDir)})
	}
	if len(res.NativeFiles) > 0 {
		rows = append(rows, []string{"native_files", EscapeCell(strings.Join(res.NativeFiles, ", "))})
	}
	return columns(nil, rows)
}

// ChatImport renders `gig chat import` for native/canonical or prompt modes.
func ChatImport(res chats.ImportResult) string {
	if res.Mode == chats.ImportModePrompt && res.Prompt != nil {
		return *res.Prompt + "\n"
	}
	chat := ""
	if res.Chat != nil {
		chat = *res.Chat
	}
	return fmt.Sprintf("%s  (%s)  %s\n", EscapeCell(chat), EscapeCell(res.Mode), EscapeCell(res.Path))
}

// SwitchPrepareInfo holds the resolved fields rendered by `gig switch --prepare`.
type SwitchPrepareInfo struct {
	Mode     string
	ExportID string
	Origin   chats.Origin
	CLI      string
	Model    string
	Effort   string
	Chat     *string
	Path     string
	Cwd      string
	Argv     []string
	Prompt   *string
}

// SwitchPrepare renders `gig switch --prepare` human summary without printing
// any env values.
func SwitchPrepare(info SwitchPrepareInfo) string {
	rows := [][]string{
		{"mode", EscapeCell(info.Mode)},
		{"export_id", EscapeCell(info.ExportID)},
		{"origin", EscapeCell(info.Origin.CLI + ":" + info.Origin.ID)},
		{"cli", EscapeCell(info.CLI)},
		{"model", EscapeCell(orDash(info.Model))},
		{"effort", EscapeCell(orDash(info.Effort))},
	}
	if info.Chat != nil {
		rows = append(rows, []string{"chat", EscapeCell(*info.Chat)})
	}
	rows = append(rows,
		[]string{"path", EscapeCell(info.Path)},
		[]string{"cwd", EscapeCell(info.Cwd)},
		[]string{"argv", QuoteArgv(info.Argv)},
	)
	if info.Prompt != nil {
		rows = append(rows, []string{"prompt", EscapeCell(*info.Prompt)})
	}
	return columns(nil, rows)
}

func SkillDirs(rows []clis.SkillDirs) string {
	var table [][]string
	for _, row := range rows {
		for _, dir := range row.Dirs {
			table = append(table, []string{EscapeCell(row.CLI), "user", EscapeCell(dir)})
		}
		for _, dir := range row.Project {
			table = append(table, []string{EscapeCell(row.CLI), "project", EscapeCell(dir)})
		}
	}
	return columns([]string{"CLI", "SCOPE", "DIR"}, table)
}

// EventsList renders `gig events ls`: one row per CLI.
func EventsList(rows []events.ListRow) string {
	var table [][]string
	for _, row := range rows {
		installer := "-"
		if row.Installer != nil {
			installer = *row.Installer
		}
		moments := "-"
		if len(row.Moments) > 0 {
			moments = strings.Join(row.Moments, ",")
		}
		tools := "-"
		if len(row.Tools) > 0 {
			tools = strings.Join(row.Tools, ",")
		}
		table = append(table, []string{EscapeCell(row.CLI), EscapeCell(installer), EscapeCell(row.Path), EscapeCell(moments), EscapeCell(tools), detailCell(row.Detail)})
	}
	return columns([]string{"CLI", "INSTALLER", "PATH", "MOMENTS", "TOOLS", "DETAIL"}, table)
}

// EventsStatus renders `gig hooks status`: one row per (cli, tool) and, when
// subscribers exist, a Subscribers table.
func EventsStatus(rows []events.StatusRow, subs []events.SubscriberStatus) string {
	var table [][]string
	for _, row := range rows {
		table = append(table, []string{EscapeCell(row.CLI), EscapeCell(row.Tool), row.State(), EscapeCell(row.Path), detailCell(row.Detail)})
	}
	out := columns([]string{"CLI", "TOOL", "STATE", "PATH", "DETAIL"}, table)
	if len(subs) == 0 {
		return out
	}
	subTable := make([][]string, 0, len(subs))
	for _, s := range subs {
		state := "runnable"
		if !s.Runnable {
			state = "dangling"
		}
		moments := "all"
		if len(s.Moments) > 0 {
			moments = strings.Join(s.Moments, ",")
		}
		clisList := "all"
		if len(s.CLIs) > 0 {
			clisList = strings.Join(s.CLIs, ",")
		}
		subTable = append(subTable, []string{
			EscapeCell(s.Tool),
			state,
			EscapeCell(moments),
			EscapeCell(clisList),
			EscapeCell(QuoteArgv(s.Argv)),
			detailCell(s.Detail),
		})
	}
	return out + "\nSubscribers\n" + columns([]string{"TOOL", "STATE", "MOMENTS", "CLIS", "ARGV", "DETAIL"}, subTable)
}

// detailCell renders a row's detail, which may explain a conflict or a read
// problem, with the same placeholder the other cells use when empty.
func detailCell(detail string) string {
	if detail == "" {
		return "-"
	}
	return EscapeCell(detail)
}

// Doctor renders the checks, their totals and the session preset selection.
func Doctor(report doctor.Report) string {
	rows := make([][]string, 0, len(report.Checks))
	counts := make(map[doctor.Status]int)
	for _, c := range report.Checks {
		rows = append(rows, []string{strings.ToUpper(string(c.Status)), doctorCheckLabel(c.Name), EscapeCell(c.Detail)})
		counts[c.Status]++
	}
	var b strings.Builder
	b.WriteString(columns(nil, rows))
	fmt.Fprintf(&b, "%d checks: %d ok, %d warn, %d fail\n", len(rows), counts[doctor.OK], counts[doctor.Warn], counts[doctor.Fail])
	if report.Here != nil {
		b.WriteString("\n" + labelHere + "\n")
		rows = rows[:0]
		for _, source := range report.Here.Sources {
			mark := ""
			if source.Used {
				mark = defaultMark
			}
			rows = append(rows, []string{mark, EscapeCell(doctorSourceLabel(source)), EscapeCell(source.Outcome)})
		}
		b.WriteString(columns(nil, rows))
	}
	return b.String()
}

func doctorCheckLabel(name string) string {
	switch name {
	case doctor.CheckConfigRoot:
		return labelConfigRoot
	case doctor.CheckWorkingDirectory:
		return labelWorkingDirectory
	case doctor.CheckModelCache:
		return labelModelCache
	}
	if dir, ok := strings.CutPrefix(name, doctor.FilesCheckPrefix); ok {
		return dir + "/"
	}
	group, item, ok := strings.Cut(name, ":")
	if !ok {
		return name
	}
	return group + " " + item
}

func doctorSourceLabel(source doctor.HereSource) string {
	switch source.Source {
	case resolve.OriginHook:
		return PresetLabel(resolve.Origin{Preset: resolve.OriginHook, PresetHook: source.Name, PresetDetail: source.Detail})
	case resolve.OriginConfig:
		return config.MachineFile
	case resolve.OriginRepo:
		return presets.RepoFileName
	default:
		return labelBuiltIn
	}
}

// CLIShow renders `gig clis show`: a comment naming the definition and where
// it came from, then the flattened definition as YAML.
func CLIShow(d *clis.Definition) (string, error) {
	where := d.Source
	if d.Source == clis.SourceUser {
		where = fmt.Sprintf("%s: %s", clis.SourceUser, d.Path)
	}
	var body strings.Builder
	enc := yaml.NewEncoder(&body)
	enc.SetIndent(2)
	if err := enc.Encode(d.YAMLView()); err != nil {
		return "", err
	}
	if err := enc.Close(); err != nil {
		return "", err
	}
	return fmt.Sprintf("# %s (%s)\n%s", d.Name, where, body.String()), nil
}

// PresetList renders `gig preset ls` as aligned NAME / SOURCE / DEFAULT /
// DESCRIPTION columns under a header row; DEFAULT is `*` for the machine default.
func PresetList(list []presets.Listing) string {
	nameW, srcW, defW := len("NAME"), len("SOURCE"), len("DEFAULT")
	for _, p := range list {
		nameW, srcW = max(nameW, len(p.Name)), max(srcW, len(p.Source))
	}
	nameW += ColumnGap
	srcW += ColumnGap
	defW += ColumnGap
	var b strings.Builder
	fmt.Fprintf(&b, "%-*s%-*s%-*s%s\n", nameW, "NAME", srcW, "SOURCE", defW, "DEFAULT", "DESCRIPTION")
	for _, p := range list {
		mark := ""
		if p.Default {
			mark = defaultMark
		}
		desc := strings.Join(strings.Fields(p.Description), " ")
		fmt.Fprintf(&b, "%-*s%-*s%-*s%s\n", nameW, p.Name, srcW, p.Source, defW, mark, desc)
	}
	return b.String()
}

// PresetShow renders `gig preset show`: a comment naming the preset and where
// it came from, then the preset as written, as YAML.
func PresetShow(e presets.Entry) (string, error) {
	where := e.Source
	if e.Path != "" {
		where = fmt.Sprintf("%s: %s", e.Source, e.Path)
	}
	body, err := presets.Marshal(e.Preset)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("# %s (%s)\n%s", e.Name, where, body), nil
}

// AliasList renders `gig alias ls` as aligned ALIAS / ROLE / SOURCE columns
// under a header row; SOURCE is shipped, user, disabled or shadowed.
func AliasList(list []aliases.Entry) string {
	rows := make([][]string, len(list))
	for i, e := range list {
		rows[i] = []string{EscapeCell(e.Name), EscapeCell(e.Role), e.Source}
	}
	return columns([]string{"ALIAS", "ROLE", "SOURCE"}, rows)
}

// RoleList renders `gig role ls` as aligned NAME / SOURCE / BY / ABOUT columns
// under a header row; BY is the owning tools, comma-joined.
func RoleList(list []roles.Entry) string {
	rows := make([][]string, len(list))
	for i, e := range list {
		rows[i] = []string{e.Name, e.Source, strings.Join(e.By, ","), e.About}
	}
	return columns([]string{"NAME", "SOURCE", "BY", "ABOUT"}, rows)
}

// HookList renders `gig hook ls` as aligned NAME / COMMAND columns under a
// header row; COMMAND is the shell-quoted argv.
func HookList(list []hooks.Hook) string {
	rows := make([][]string, len(list))
	for i, h := range list {
		rows[i] = []string{h.Name, QuoteArgv(h.Argv)}
	}
	return columns([]string{"NAME", "COMMAND"}, rows)
}

// columns lays out a header and rows, padding each column except the last to
// its widest display width plus ColumnGap.
func columns(header []string, rows [][]string) string {
	if header != nil {
		rows = append([][]string{header}, rows...)
	}
	if len(rows) == 0 {
		return ""
	}
	widths := ColumnWidths(nil, rows)
	var b strings.Builder
	for _, r := range rows {
		var line strings.Builder
		for i, cell := range r[:len(r)-1] {
			line.WriteString(PadCell(cell, widths[i]+ColumnGap))
		}
		line.WriteString(r[len(r)-1])
		b.WriteString(strings.TrimRight(line.String(), " "))
		b.WriteByte('\n')
	}
	return b.String()
}

// ColumnWidths returns each column's maximum display width. A nil header
// measures the rows alone.
func ColumnWidths(header []string, rows [][]string) []int {
	if header != nil {
		rows = append([][]string{header}, rows...)
	}
	if len(rows) == 0 {
		return nil
	}
	widths := make([]int, len(rows[0]))
	for _, row := range rows {
		for i, cell := range row {
			widths[i] = max(widths[i], DisplayWidth(cell))
		}
	}
	return widths
}

// PadCell pads an already escaped cell to its display width.
func PadCell(cell string, width int) string {
	return cell + strings.Repeat(" ", max(0, width-DisplayWidth(cell)))
}

// ClipCell limits a cell to width, marking any truncation with an ellipsis.
func ClipCell(cell string, width int) string {
	if width <= 0 {
		return ""
	}
	if DisplayWidth(cell) <= width {
		return cell
	}
	head, _ := SplitCell(cell, width-1)
	return head + "…"
}

// SplitCell splits an unstyled line at a display-width boundary.
func SplitCell(cell string, width int) (head, tail string) {
	used := 0
	for i, r := range cell {
		used += runeWidth(r)
		if used > width {
			return cell[:i], cell[i:]
		}
	}
	return cell, ""
}

// DisplayWidth applies the roster's bounded per-rune width rule.
func DisplayWidth(s string) int {
	width := 0
	for _, r := range s {
		width += runeWidth(r)
	}
	return width
}

// wideRunes decides which runes take two cells, as Bubble Tea's renderer
// does by default: go-runewidth's East Asian Wide and Fullwidth data, with
// ambiguous-width runes narrow. The menu and the terminal then agree on its
// frame. Unlike the renderer, it reads no environment variable.
var wideRunes = &runewidth.Condition{EastAsianWidth: false, StrictEmojiNeutral: true}

func runeWidth(r rune) int {
	switch {
	case unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf),
		r >= 0x1160 && r <= 0x11ff, // Hangul medial and final jamo
		r >= 0xd7b0 && r <= 0xd7ff: // Hangul medial and final jamo extension
		return 0
	case wideRunes.RuneWidth(r) == 2:
		return 2
	default:
		return 1
	}
}

// ModelLine is one row of `gig models`: a model of one CLI.
type ModelLine struct {
	CLI, Model, Label string
	Efforts           []string
	Source            string
	Default           bool
}

// Models renders `gig models` as aligned CLI / MODEL / LABEL / EFFORTS /
// SOURCE / DEFAULT columns under a header row; DEFAULT is `*` on the model the
// CLI itself defaults to.
func Models(lines []ModelLine) string {
	rows := make([][]string, len(lines))
	for i, l := range lines {
		mark := ""
		if l.Default {
			mark = defaultMark
		}
		rows[i] = []string{l.CLI, l.Model, l.Label, orDash(strings.Join(l.Efforts, ",")), l.Source, mark}
	}
	return columns([]string{"CLI", "MODEL", "LABEL", "EFFORTS", "SOURCE", "DEFAULT"}, rows)
}

// ModelSummaryLine is one row of a bare `gig models`: one CLI, how many models
// it lists, the model it defaults to ("" when unknown) and where the answer
// came from.
type ModelSummaryLine struct {
	CLI     string
	Models  int
	Default string
	Source  string
}

// ModelSummary renders a bare `gig models` as aligned CLI / MODELS / DEFAULT /
// SOURCE columns under a header row, one row per CLI. A model id comes from
// discovery, so its line breaks and controls are shown escaped.
func ModelSummary(lines []ModelSummaryLine) string {
	rows := make([][]string, len(lines))
	for i, l := range lines {
		rows[i] = []string{l.CLI, strconv.Itoa(l.Models), EscapeCell(orDash(l.Default)), l.Source}
	}
	return columns([]string{"CLI", "MODELS", "DEFAULT", "SOURCE"}, rows)
}

// AuthStatus renders `gig auth status` as aligned CLI / INSTALLED / STATUS /
// METHOD / LOGIN columns under a header row.
func AuthStatus(rows []auth.Result) string {
	table := make([][]string, len(rows))
	for i, r := range rows {
		installed := "no"
		if r.Installed {
			installed = "yes"
		}
		login := emptyValue
		if len(r.Login) > 0 {
			login = QuoteArgv(r.Login)
		}
		table[i] = []string{
			EscapeCell(r.CLI),
			installed,
			EscapeCell(r.Status),
			EscapeCell(orDash(r.Method)),
			EscapeCell(login),
		}
	}
	return columns([]string{"CLI", "INSTALLED", "STATUS", "METHOD", "LOGIN"}, table)
}

// Quota renders `gig quota` as aligned CLI / AVAILABLE / WINDOWS / RESET / NOTE
// columns under a header row.
func Quota(rows []quota.Result) string {
	table := make([][]string, len(rows))
	for i, r := range rows {
		avail := "no"
		if r.Available {
			avail = "yes"
		}
		table[i] = []string{
			EscapeCell(r.CLI),
			avail,
			EscapeCell(formatQuotaWindows(r.Windows)),
			EscapeCell(orDash(r.ResetAt)),
			EscapeCell(orDash(r.Note)),
		}
	}
	return columns([]string{"CLI", "AVAILABLE", "WINDOWS", "RESET", "NOTE"}, table)
}

func formatQuotaWindows(windows []quota.Window) string {
	if len(windows) == 0 {
		return emptyValue
	}
	parts := make([]string, len(windows))
	for i, w := range windows {
		var segs []string
		segs = append(segs, w.Name)
		if w.UsedPercent != nil {
			segs = append(segs, fmt.Sprintf("%.1f%%", *w.UsedPercent))
		}
		if w.WindowMinutes != nil && *w.WindowMinutes > 0 {
			segs = append(segs, "("+formatWindowMinutes(*w.WindowMinutes)+")")
		}
		parts[i] = strings.Join(segs, " ")
	}
	return strings.Join(parts, ", ")
}

func formatWindowMinutes(mins int) string {
	switch {
	case mins%1440 == 0:
		return fmt.Sprintf("%dd", mins/1440)
	case mins%60 == 0:
		return fmt.Sprintf("%dh", mins/60)
	default:
		return fmt.Sprintf("%dm", mins)
	}
}
