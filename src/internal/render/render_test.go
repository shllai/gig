package render

import (
	"strings"
	"testing"

	"github.com/sahil87/gig/internal/chats"
	"github.com/sahil87/gig/internal/clis"
	"github.com/sahil87/gig/internal/doctor"
	"github.com/sahil87/gig/internal/presets"
	"github.com/sahil87/gig/internal/quota"
	"github.com/sahil87/gig/internal/resolve"
)

func TestCLIList_AlignsInstalledColumn(t *testing.T) {
	got := CLIList([]clis.Summary{
		{Name: "agy", Source: "shipped", Description: "agy (Gemini)"},
		{Name: "claude", Source: "shipped", Installed: true, Description: "Claude Code"},
	})
	want := "NAME     SOURCE    INSTALLED   DESCRIPTION\n" +
		"agy      shipped   no          agy (Gemini)\n" +
		"claude   shipped   yes         Claude Code\n"
	if got != want {
		t.Errorf("CLIList = %q, want %q", got, want)
	}
}

func TestModelSummary_AlignsColumnsAndDashesAnUnknownDefault(t *testing.T) {
	got := ModelSummary([]ModelSummaryLine{
		{CLI: "agy", Models: 2, Source: "definition"},
		{CLI: "codex", Models: 12, Default: "gpt-6.2-sol", Source: "cache"},
		{CLI: "kimi", Models: 0, Source: "discovered"},
	})
	want := "CLI     MODELS   DEFAULT       SOURCE\n" +
		"agy     2        -             definition\n" +
		"codex   12       gpt-6.2-sol   cache\n" +
		"kimi    0        -             discovered\n"
	if got != want {
		t.Errorf("ModelSummary = %q, want %q", got, want)
	}
}

// A model id comes from a discovery command, so it can hold anything. One CLI
// stays one row.
func TestModelSummary_KeepsADefaultWithALineBreakOnOneRow(t *testing.T) {
	got := ModelSummary([]ModelSummaryLine{
		{CLI: "x", Models: 1, Default: "bad\nid\tx", Source: "discovered"},
		{CLI: "y", Models: 2, Source: "cache"},
	})
	want := "CLI   MODELS   DEFAULT      SOURCE\n" +
		"x     1        bad\\nid\\tx   discovered\n" +
		"y     2        -            cache\n"
	if got != want {
		t.Errorf("ModelSummary = %q, want %q", got, want)
	}
}

func TestDoctor_AlignsChecksAndMarksTheWinningSource(t *testing.T) {
	got := Doctor(doctor.Report{
		Checks: []doctor.Check{
			{Name: "config-root", Status: doctor.OK, Detail: "/home/u/.config/gig"},
			{Name: "files:presets", Status: doctor.Warn, Detail: "skipping a\nb"},
		},
		Here: &doctor.Here{Sources: []doctor.HereSource{
			{Source: "hook", Name: "team", Detail: "infra", Outcome: `named "codex"`, Used: true},
			{Source: "config", Outcome: "names no preset"},
		}},
	})
	want := "OK     config root   /home/u/.config/gig\n" +
		"WARN   presets/      skipping a\\nb\n" +
		"2 checks: 1 ok, 1 warn, 0 fail\n\nHere\n" +
		"*   hook team (infra)   named \"codex\"\n" +
		"    config.yaml         names no preset\n"
	if got != want {
		t.Errorf("Doctor = %q, want %q", got, want)
	}
}

func TestQuote(t *testing.T) {
	cases := map[string]string{
		"codex":       "codex",
		"-m":          "-m",
		"a=b":         "a=b",
		"my model":    "'my model'",
		"it's":        `'it'\''s'`,
		"":            "''",
		"$HOME":       "'$HOME'",
		"gpt-5.6-sol": "gpt-5.6-sol",
		"{model}":     "'{model}'",
	}
	for in, want := range cases {
		if got := Quote(in); got != want {
			t.Errorf("Quote(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPresetLabel(t *testing.T) {
	cases := []struct {
		origin resolve.Origin
		want   string
	}{
		{resolve.Origin{Preset: resolve.OriginFlag}, "--preset"},
		{resolve.Origin{Preset: resolve.OriginConfig}, "config"},
		{resolve.Origin{Preset: resolve.OriginRepo, PresetPath: "/r/gig.yaml"}, "repo /r/gig.yaml"},
		{resolve.Origin{Preset: resolve.OriginBuiltin}, "built-in"},
		{resolve.Origin{}, "built-in"},
	}
	for _, c := range cases {
		if got := PresetLabel(c.origin); got != c.want {
			t.Errorf("PresetLabel(%+v) = %q, want %q", c.origin, got, c.want)
		}
	}
}

func TestRoster_AlignsColumnsAndLabelsThePresetSource(t *testing.T) {
	decisions := []resolve.Decision{
		{Role: "session", CLI: "claude", Model: "opus", Effort: "high", Preset: "base",
			Origin: resolve.Origin{Preset: resolve.OriginFlag}},
		{Role: "worker", CLI: "kimi", Preset: "base",
			Origin: resolve.Origin{Preset: resolve.OriginHook, PresetHook: "context"}},
		{Role: "review", CLI: "claude", Model: "sonnet", Effort: "medium", Preset: "base",
			Origin: resolve.Origin{Preset: resolve.OriginHook, PresetHook: "context", PresetDetail: "group infra"}},
		{Role: "fast", CLI: "claude", Model: "sonnet", Effort: "low", Preset: "base",
			Origin: resolve.Origin{Preset: resolve.OriginConfig}},
		{Role: "alpha", CLI: "claude", Model: "sonnet", Effort: "high", Preset: "base",
			Origin: resolve.Origin{Preset: resolve.OriginRepo, PresetPath: "/r/gig.yaml"}},
		{Role: "zeta", CLI: "claude", Model: "sonnet", Effort: "high", Preset: "base",
			Origin: resolve.Origin{Preset: resolve.OriginBuiltin}},
	}
	const want = "ROLE      CLI      MODEL    EFFORT   PRESET   SOURCE\n" +
		"session   claude   opus     high     base     --preset\n" +
		"worker    kimi     -        -        base     hook context\n" +
		"review    claude   sonnet   medium   base     hook context (group infra)\n" +
		"fast      claude   sonnet   low      base     config\n" +
		"alpha     claude   sonnet   high     base     repo /r/gig.yaml\n" +
		"zeta      claude   sonnet   high     base     built-in\n"
	if got := Roster(decisions, nil); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestRoster_AlignsByDisplayWidth(t *testing.T) {
	decisions := []resolve.Decision{
		{Role: "session", CLI: "claude", Model: "模型模型模型", Effort: "high", Preset: "base"},
		{Role: "worker", CLI: "claude", Model: "Cafe\u0301", Effort: "medium", Preset: "base"},
		{Role: "review", CLI: "claude", Model: "ＡＢ", Effort: "low", Preset: "base"},
		{Role: "fast", CLI: "claude", Model: "sonnet", Effort: "low", Preset: "base"},
	}
	const want = "ROLE      CLI      MODEL          EFFORT   PRESET   SOURCE\n" +
		"session   claude   模型模型模型   high     base     built-in\n" +
		"worker    claude   Cafe\u0301           medium   base     built-in\n" +
		"review    claude   ＡＢ           low      base     built-in\n" +
		"fast      claude   sonnet         low      base     built-in\n"
	if got := Roster(decisions, nil); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestRoster_AlignsUnicodeModelWidths(t *testing.T) {
	cases := []struct {
		name  string
		model string
		cells int
	}{
		{"enclosed ideograph", "\U0001f200", 2},
		{"decomposed Hangul", "\u1112\u1161\u11ab\u1100\u1173\u11af", 4},
		{"extended Hangul jamo", "\u1100\ud7b0\ud7cb", 2},
		{"nonspacing mark", "e\u0301", 1},
		{"nonspacing mark in wide range", "\u3099", 0},
		{"enclosing mark", "e\u20dd", 1},
		{"spacing mark", "\u0915\u093e", 2},
		{"spacing mark in wide range", "A\u302e", 3},
		{"spacing mark outside wide ranges", "\u0903", 1},
		{"zero-width joiner", "\u200d", 0},
		{"emoji", "\U0001f600", 2},
		// East Asian Wide and emoji-presentation symbols outside the CJK and
		// emoji blocks, per Unicode's EastAsianWidth.txt.
		{"hot beverage", "☕", 2},
		{"watch", "⌚", 2},
		{"high voltage", "⚡", 2},
		{"white medium star", "⭐", 2},
		{"mahjong tile", "\U0001f004", 2},
		{"narrow symbol near wide ones", "❤", 1},
	}
	const header = "ROLE      CLI      MODEL   EFFORT   PRESET   SOURCE\n"
	const modelWidthWithGap = 8
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			decisions := []resolve.Decision{
				{Role: "session", CLI: "claude", Model: c.model, Effort: "high", Preset: "base"},
			}
			padding := strings.Repeat(" ", modelWidthWithGap-c.cells)
			want := header + "session   claude   " + c.model + padding + "high     base     built-in\n"
			if got := Roster(decisions, nil); got != want {
				t.Errorf("Roster = %q, want %q", got, want)
			}
		})
	}
}

func TestRoster_EscapesControlCharactersWithinCells(t *testing.T) {
	decisions := []resolve.Decision{
		{Role: "session", CLI: "claude", Model: "m\t1", Effort: "high", Preset: "base",
			Origin: resolve.Origin{Preset: resolve.OriginRepo, PresetPath: "/r\n\r\t\x1b\u0085\u2028/gig.yaml"}},
	}
	const want = "ROLE      CLI      MODEL   EFFORT   PRESET   SOURCE\n" +
		`session   claude   m\t1    high     base     repo /r\n\r\t\x1b\x85\u2028/gig.yaml` + "\n"
	if got := Roster(decisions, nil); got != want {
		t.Errorf("Roster = %q, want %q", got, want)
	}
}

func TestPresetList_AlignsColumnsAndMarksTheDefault(t *testing.T) {
	out := PresetList([]presets.Listing{
		{Name: "claude", Source: "shipped", Description: "one"},
		{Name: "a-long-name", Source: "user", Default: true, Description: "two\nlines"},
	})
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("lines = %q", lines)
	}
	def, desc := strings.Index(lines[0], "DEFAULT"), strings.Index(lines[0], "DESCRIPTION")
	if lines[1][def] != ' ' || lines[2][def] != '*' || lines[1][desc:] != "one" || lines[2][desc:] != "two lines" {
		t.Errorf("columns misaligned:\n%s", out)
	}
}

func TestPresetShow_HeaderNamesSourceAndPath(t *testing.T) {
	shipped, err := PresetShow(presets.Entry{Name: "claude-codex-kimi", Source: "shipped",
		Preset: presets.Preset{Extends: "claude", Roles: map[string]presets.RolePick{"worker": {CLI: "codex"}}}})
	if err != nil || shipped != "# claude-codex-kimi (shipped)\nextends: claude\nroles:\n  worker:\n    cli: codex\n" {
		t.Errorf("shipped: %q, %v", shipped, err)
	}
	user, _ := PresetShow(presets.Entry{Name: "mine", Source: "user", Path: "/h/mine.yaml"})
	if user != "# mine (user: /h/mine.yaml)\n{}\n" {
		t.Errorf("user: %q", user)
	}
}

// R13: the ROLE cell carries the role's effective aliases, sorted, in
// parentheses; a role with no aliases is unchanged.
func TestRoster_ShowsRoleAliases(t *testing.T) {
	decisions := []resolve.Decision{
		{Role: "session", CLI: "claude", Model: "opus", Effort: "high", Preset: "base"},
		{Role: "fast", CLI: "claude", Model: "sonnet", Effort: "medium", Preset: "base"},
		{Role: "worker", CLI: "claude", Model: "sonnet", Effort: "high", Preset: "base"},
	}
	aliases := map[string][]string{
		"session": {"research", "think"},
		"fast":    {"quick"},
	}
	const want = "ROLE                        CLI      MODEL    EFFORT   PRESET   SOURCE\n" +
		"session (research, think)   claude   opus     high     base     built-in\n" +
		"fast (quick)                claude   sonnet   medium   base     built-in\n" +
		"worker                      claude   sonnet   high     base     built-in\n"
	if got := Roster(decisions, aliases); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestChatStats_RendersSessionLine(t *testing.T) {
	model := "claude-opus-4-6"
	effort := "high"
	capTok := 1000000
	capSrc := "catalog"
	outTok := 920
	dur := int64(842000)
	cost := 0.64
	costSrc := "family_table"

	s := chats.Stats{
		Chat:           "claude:6f1c2a9e-0000-4000-8000-000000000001",
		CLI:            "claude",
		ID:             "6f1c2a9e-0000-4000-8000-000000000001",
		Model:          &model,
		Effort:         &effort,
		UsedTokens:     41200,
		CapacityTokens: &capTok,
		CapacitySource: &capSrc,
		OutputTokens:   &outTok,
		ObservedAt:     "2026-12-19T12:14:02Z",
		Session: &chats.SessionStats{
			Turns:            14,
			InputTokens:      182400,
			OutputTokens:     19320,
			CacheReadTokens:  140000,
			CacheWriteTokens: 12000,
			DurationMs:       &dur,
			EstimatedCostUSD: &cost,
			CostSource:       &costSrc,
		},
	}
	want := "claude:6f1c2a9e-0000-4000-8000-000000000001  41200/1000000 (4.1%)  out=920  model=claude-opus-4-6  effort=high  2026-12-19T12:14:02Z\n" +
		"session  turns=14  in=182400  out=19320  cache_read=140000  cache_write=12000  duration=14m2s  cost=$0.64"
	if got := ChatStats(s); got != want {
		t.Errorf("ChatStats full =\n%q\nwant\n%q", got, want)
	}

	// Zero cache counts and nil duration/cost are omitted; nil Session keeps 1 line.
	smallCost := 0.0042
	smallDur := int64(750)
	sSmall := s
	sSmall.Session = &chats.SessionStats{
		Turns:            1,
		InputTokens:      100,
		OutputTokens:     50,
		DurationMs:       &smallDur,
		EstimatedCostUSD: &smallCost,
		CostSource:       &costSrc,
	}
	wantSmall := "claude:6f1c2a9e-0000-4000-8000-000000000001  41200/1000000 (4.1%)  out=920  model=claude-opus-4-6  effort=high  2026-12-19T12:14:02Z\n" +
		"session  turns=1  in=100  out=50  duration=750ms  cost=$0.0042"
	if got := ChatStats(sSmall); got != wantSmall {
		t.Errorf("ChatStats small =\n%q\nwant\n%q", got, wantSmall)
	}

	sNoSess := s
	sNoSess.Session = nil
	if got := ChatStats(sNoSess); strings.Contains(got, "\n") {
		t.Errorf("ChatStats without Session should be single line, got %q", got)
	}
}

func TestQuota_AlignsColumns(t *testing.T) {
	pct1, pct2 := 12.5, 4.0
	m1, m2 := 10080, 300
	got := Quota([]quota.Result{
		{
			CLI:       "codex",
			Available: true,
			Windows: []quota.Window{
				{Name: "primary", UsedPercent: &pct1, WindowMinutes: &m1, ResetAt: "2026-12-26T00:00:00Z"},
				{Name: "secondary", UsedPercent: &pct2, WindowMinutes: &m2, ResetAt: "2026-12-19T17:00:00Z"},
			},
			ResetAt: "2026-12-19T17:00:00Z",
			Note:    "plan: pro",
		},
		{
			CLI:       "claude",
			Available: false,
			Windows:   []quota.Window{},
			Note:      "no local non-secret quota source",
		},
	})
	want := "CLI      AVAILABLE   WINDOWS                                   RESET                  NOTE\n" +
		"codex    yes         primary 12.5% (7d), secondary 4.0% (5h)   2026-12-19T17:00:00Z   plan: pro\n" +
		"claude   no          -                                         -                      no local non-secret quota source\n"
	if got != want {
		t.Errorf("Quota =\n%q\nwant\n%q", got, want)
	}
}
