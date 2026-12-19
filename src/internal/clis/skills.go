package clis

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// SkillDirs is one CLI's skill directories as `gig skills dirs` reports them:
// user directories expanded to absolute paths at call time, and project
// directories left as written (relative to a repository root). Both arrays are
// always present.
type SkillDirs struct {
	CLI     string   `json:"cli"`
	Dirs    []string `json:"dirs"`
	Project []string `json:"project"`
}

// SkillDirsRows returns the rows `gig skills dirs` prints. When named, it is
// the lookup of cli (installed or not); otherwise it is every definition that
// is installed (per the supplied predicate) and carries skills, in List order.
// named is distinct from cli != "": an explicitly supplied empty name is the
// lookup of an unknown CLI, not the no-argument form.
func (s *Set) SkillDirsRows(cli string, named bool, installed func(*Definition) bool) ([]SkillDirs, error) {
	var chosen []*Definition
	if named {
		def, err := s.Lookup(cli)
		if err != nil {
			return nil, err
		}
		chosen = append(chosen, def)
	} else {
		for _, def := range s.List() {
			if def.Skills != nil && installed(def) {
				chosen = append(chosen, def)
			}
		}
	}
	rows := make([]SkillDirs, 0, len(chosen))
	for _, def := range chosen {
		row, err := SkillDirsFor(def)
		if err != nil {
			return nil, err
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// SkillDirsFor expands def's skills for the current environment. A definition
// with no skills key yields empty lists.
//
// Reading the *agent CLI's* home variable (CLAUDE_CONFIG_DIR, CODEX_HOME and
// so on) is a fact about that CLI, not a gig preference, so Constitution VI
// does not apply.
func SkillDirsFor(def *Definition) (SkillDirs, error) {
	out := SkillDirs{CLI: def.Name, Dirs: []string{}, Project: []string{}}
	if def.Skills == nil {
		return out, nil
	}
	for _, entry := range def.Skills.Dirs {
		expanded, err := ExpandSkillDir(entry)
		if err != nil {
			return out, err
		}
		out.Dirs = append(out.Dirs, expanded)
	}
	out.Project = append(out.Project, def.Skills.Project...)
	return out, nil
}

// ExpandSkillDir expands one user skill directory: ~ and ~/… use $HOME, and
// ${NAME:-default} uses $NAME when it is set, non-empty and absolute, otherwise
// the default (~-expanded). A relative override is treated as unset, and a
// relative $HOME is an error rather than a relative row, so every user path
// that is returned is absolute.
func ExpandSkillDir(entry string) (string, error) {
	if m := envDirRE.FindStringSubmatch(entry); m != nil {
		prefix, rest := os.Getenv(m[1]), entry[len(m[0]):]
		if !filepath.IsAbs(prefix) {
			expanded, err := expandHome(m[2])
			if err != nil {
				return "", err
			}
			prefix = expanded
		}
		return prefix + rest, nil
	}
	return expandHome(entry)
}

// ExpandHome resolves a CLI's canonical config home directory at call time:
// when h.Env is set and os.Getenv(h.Env) is an absolute path, that override is
// returned; otherwise h.Default is ~-expanded.
func ExpandHome(h *Home) (string, error) {
	if h == nil {
		return "", errors.New("home is not configured")
	}
	if h.Env != "" {
		if prefix := os.Getenv(h.Env); filepath.IsAbs(prefix) {
			return prefix, nil
		}
	}
	if h.Default == "" {
		return "", errors.New("home.default is empty")
	}
	return expandHome(h.Default)
}

func expandHome(path string) (string, error) {
	if path != "~" && !strings.HasPrefix(path, "~/") {
		return path, nil
	}
	home := os.Getenv("HOME")
	if home == "" {
		return "", errors.New("cannot expand ~: $HOME is not set")
	}
	if !filepath.IsAbs(home) {
		return "", fmt.Errorf("cannot expand ~: $HOME=%q is not absolute", home)
	}
	return home + path[1:], nil
}
