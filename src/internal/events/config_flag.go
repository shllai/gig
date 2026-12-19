package events

import (
	"fmt"
	"slices"
	"strings"

	"github.com/sahil87/gig/internal/clis"
	"github.com/sahil87/gig/internal/tomledit"
)

// ConfigFlagPath expands cf.Path at call time and refuses any `..` component.
func ConfigFlagPath(cf *clis.EventConfigFlag) (string, error) {
	return expandEventPath(cf.Path)
}

// ensureConfigFlag ensures cf.Section.cf.Key = true in cf.Path using atomic
// line-preserving TOML edits.
func ensureConfigFlag(cf *clis.EventConfigFlag, dryRun bool) (path string, changed, flipped bool, prev string, err error) {
	path, err = ConfigFlagPath(cf)
	if err != nil {
		return path, false, false, "", err
	}
	changed, err = withConfig(path, dryRun, 0o600, func(cur []byte, exists bool) ([]byte, error) {
		if !exists {
			flipped, prev = true, "absent"
			return []byte(fmt.Sprintf("[%s]\n%s = true\n", cf.Section, cf.Key)), nil
		}
		parts := tomledit.Parts(string(cur))
		lines := partsToLines(parts)
		ctx, err := tomledit.Contexts(lines)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}

		scan, err := scanConfigFlag(lines, ctx, cf)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if scan.found {
			if scan.val {
				flipped = false
				return cur, nil
			}
			flipped, prev = true, "false"
			updated := slices.Clone(parts)
			updated[scan.valLine] = replaceTOMLSpan(updated[scan.valLine], scan.valStart, scan.valEnd, "true")
			return []byte(strings.Join(updated, "")), nil
		}

		flipped, prev = true, "absent"
		style := tomledit.TermStyle(parts)
		if scan.sectionHeader >= 0 {
			insertAt := scan.sectionLastKey + 1
			if scan.sectionLastKey < 0 {
				insertAt = scan.sectionHeader + 1
			}
			return []byte(insertConfigFlagLine(parts, insertAt, fmt.Sprintf("%s = true%s", cf.Key, style), style)), nil
		}
		block := fmt.Sprintf("[%s]\n%s = true\n", cf.Section, cf.Key)
		return []byte(insertTOMLBlock(parts, -1, block, style)), nil
	})
	return path, changed, flipped, prev, err
}

// revertConfigFlag restores cf.Section.cf.Key back to its prior state when gig
// was the one that enabled it.
func revertConfigFlag(cf *clis.EventConfigFlag, prev string, dryRun bool) (changed bool, err error) {
	path, err := ConfigFlagPath(cf)
	if err != nil {
		return false, err
	}
	return withConfig(path, dryRun, 0o600, func(cur []byte, exists bool) ([]byte, error) {
		if !exists {
			return cur, nil
		}
		parts := tomledit.Parts(string(cur))
		lines := partsToLines(parts)
		ctx, err := tomledit.Contexts(lines)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		scan, err := scanConfigFlag(lines, ctx, cf)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if !scan.found {
			return cur, nil
		}
		if prev == "false" {
			if !scan.val {
				return cur, nil
			}
			updated := slices.Clone(parts)
			updated[scan.valLine] = replaceTOMLSpan(updated[scan.valLine], scan.valStart, scan.valEnd, "false")
			return []byte(strings.Join(updated, "")), nil
		}
		if !scan.val {
			return cur, nil
		}

		protected := make([]bool, len(parts))
		for i := len(parts); i > 0 && tomledit.IsBlank(lines[i-1]); i-- {
			protected[i-1] = true
		}

		// Delete the key line; also delete the [section] header (and any blank
		// lines inside the emptied section) if it now holds no remaining keys or
		// comments.
		drop := map[int]bool{scan.valLine: true}
		if scan.inSection && scan.sectionHeader >= 0 {
			sectionEmpty := true
			for i := scan.sectionHeader + 1; i < scan.sectionEnd; i++ {
				if i == scan.valLine {
					continue
				}
				if !tomledit.IsBlank(lines[i]) {
					sectionEmpty = false
					break
				}
			}
			if sectionEmpty {
				for i := scan.sectionHeader; i < scan.sectionEnd; i++ {
					if !protected[i] {
						drop[i] = true
					}
				}
			}
		}
		var keep []int
		for i := range parts {
			if !drop[i] {
				keep = append(keep, i)
			}
		}
		keep = tomledit.CollapseBlankGaps(lines, keep, protected)
		out := make([]string, len(keep))
		for i, idx := range keep {
			out[i] = parts[idx]
		}
		return []byte(strings.Join(out, "")), nil
	})
}

type configFlagScan struct {
	found          bool
	val            bool
	valLine        int
	valStart       int
	valEnd         int
	inSection      bool
	sectionHeader  int
	sectionLastKey int
	sectionEnd     int
}

func scanConfigFlag(lines []string, ctx tomledit.Context, cf *clis.EventConfigFlag) (configFlagScan, error) {
	res := configFlagScan{sectionHeader: -1, sectionLastKey: -1, sectionEnd: len(lines)}
	curSection := ""
	inTargetSection := false

	for i, line := range lines {
		if !ctx.TopLevel[i] {
			continue
		}
		if headerParts, isArray, ok := tomledit.ParseTableHeaderParts(line); ok {
			if inTargetSection {
				res.sectionEnd = i
				inTargetSection = false
			}
			if res.found {
				break
			}
			switch {
			case isArray:
				curSection = "\x00" + strings.Join(headerParts, ".")
			case len(headerParts) == 1:
				curSection = headerParts[0]
				if curSection == cf.Section && res.sectionHeader < 0 {
					res.sectionHeader = i
					inTargetSection = true
				}
			default:
				curSection = strings.Join(headerParts, ".")
			}
			continue
		}

		trimmed := strings.TrimLeft(line, " \t")
		if trimmed == "" || trimmed[0] == '#' {
			continue
		}
		keyParts, rest, kok, kerr := tomledit.ParseKeyParts(trimmed)
		if kerr != nil || !kok {
			continue
		}
		rest = strings.TrimLeft(rest, " \t")
		if !strings.HasPrefix(rest, "=") {
			continue
		}
		if inTargetSection {
			bodyEnd := i + 1
			for bodyEnd < len(lines) && !ctx.TopLevel[bodyEnd] {
				bodyEnd++
			}
			res.sectionLastKey = bodyEnd - 1
		}
		if res.found {
			continue
		}
		isSectionKey := curSection == cf.Section && len(keyParts) == 1 && keyParts[0] == cf.Key
		isDottedKey := curSection == "" && len(keyParts) == 2 && keyParts[0] == cf.Section && keyParts[1] == cf.Key
		if !isSectionKey && !isDottedKey {
			continue
		}
		val, start, end, err := parseTOMLBoolSpan(line, rest)
		if err != nil {
			return res, fmt.Errorf("line %d: %s.%s: %w", i+1, cf.Section, cf.Key, err)
		}
		res.found = true
		res.val = val
		res.valLine = i
		res.valStart = start
		res.valEnd = end
		res.inSection = isSectionKey
		if !inTargetSection {
			break
		}
	}
	return res, nil
}

func parseTOMLBoolSpan(line, eqRest string) (val bool, start, end int, err error) {
	afterEq := strings.TrimLeft(eqRest[1:], " \t")
	offset := len(line) - len(afterEq)
	for _, cand := range []struct {
		lit string
		b   bool
	}{{"true", true}, {"false", false}} {
		if !strings.HasPrefix(afterEq, cand.lit) {
			continue
		}
		n := len(cand.lit)
		if len(afterEq) == n || afterEq[n] == ' ' || afterEq[n] == '\t' || afterEq[n] == '#' {
			tail := strings.TrimLeft(afterEq[n:], " \t")
			if tail != "" && tail[0] != '#' {
				return false, 0, 0, fmt.Errorf("unexpected text after boolean")
			}
			return cand.b, offset, offset + n, nil
		}
	}
	return false, 0, 0, fmt.Errorf("expected a boolean (true or false)")
}

func replaceTOMLSpan(part string, start, end int, replacement string) string {
	return part[:start] + replacement + part[end:]
}

func partsToLines(parts []string) []string {
	lines := make([]string, len(parts))
	for i, p := range parts {
		lines[i] = tomledit.LineText(p)
	}
	return lines
}

func insertConfigFlagLine(parts []string, at int, newLine, style string) string {
	out := make([]string, 0, len(parts)+1)
	if at > len(parts) {
		at = len(parts)
	}
	out = append(out, parts[:at]...)
	if at > 0 && !tomledit.Terminated(out[len(out)-1]) {
		out[len(out)-1] += style
	}
	out = append(out, newLine)
	out = append(out, parts[at:]...)
	return strings.Join(out, "")
}
