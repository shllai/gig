package hooks

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/sahil87/gig/internal/config"
	"github.com/sahil87/gig/internal/roles"
)

const (
	dirName       = "context.d"
	legacyDirName = "hooks.d"
	fileExt       = ".yaml"
	keyArgv       = "argv"
)

// Hook is one registered context provider: context.d/<Name>.yaml (or legacy
// hooks.d/<Name>.yaml).
type Hook struct {
	Name string   `json:"name"`
	Argv []string `json:"argv"`
	Path string   `json:"path"`
}

// Set is the registered context providers in run order: byte-wise by name.
type Set struct {
	Hooks           []Hook
	Warnings        []string // all problems found while loading, without "warning:"
	ContextWarnings []string // warnings from context.d/ only
	DirError        error    // context.d directory read error, including a missing directory
	LegacyNames     []string // hook names loaded from legacy hooks.d/, sorted
	LegacyWarnings  []string // warnings from legacy hooks.d/ only
	LegacyDirError  error    // legacy hooks.d directory read error, including a missing directory
}

// Load reads every file under <root>/context.d, then falls back to legacy
// <root>/hooks.d for any hook name not present in context.d. Reading is
// fail-open (Constitution III): a missing directory is empty, and an
// unreadable or malformed file, or one whose name is not a valid hook name, is
// skipped with a warning.
func Load(root string) *Set {
	s := &Set{}
	seen := map[string]bool{}

	ctxHooks, ctxWarnings, ctxErr := loadDir(filepath.Join(root, dirName), seen)
	s.Hooks = append(s.Hooks, ctxHooks...)
	s.ContextWarnings = ctxWarnings
	s.Warnings = append(s.Warnings, ctxWarnings...)
	s.DirError = ctxErr

	legHooks, legWarnings, legErr := loadDir(filepath.Join(root, legacyDirName), seen)
	s.Hooks = append(s.Hooks, legHooks...)
	for _, h := range legHooks {
		s.LegacyNames = append(s.LegacyNames, h.Name)
	}
	s.LegacyWarnings = legWarnings
	s.Warnings = append(s.Warnings, legWarnings...)
	s.LegacyDirError = legErr

	sort.Slice(s.Hooks, func(i, j int) bool { return s.Hooks[i].Name < s.Hooks[j].Name })
	sort.Strings(s.LegacyNames)
	return s
}

func loadDir(dir string, seen map[string]bool) ([]Hook, []string, error) {
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, err
	}
	var loaded []Hook
	var warnings []string
	for _, f := range files {
		if f.IsDir() || !strings.HasSuffix(f.Name(), fileExt) || strings.HasPrefix(f.Name(), ".") {
			continue
		}
		name := strings.TrimSuffix(f.Name(), fileExt)
		if seen[name] {
			continue
		}
		seen[name] = true
		path := filepath.Join(dir, f.Name())
		if !roles.ValidName(name) {
			warnings = append(warnings, fmt.Sprintf("skipping %s: %q is not a valid hook name", path, name))
			continue
		}
		argv, fileWarnings, err := readArgv(path)
		warnings = append(warnings, fileWarnings...)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("skipping %s: %v", path, err))
			continue
		}
		loaded = append(loaded, Hook{Name: name, Argv: argv, Path: path})
	}
	return loaded, warnings, nil
}

// readArgv reads a hook file's argv. The warnings are for ignored keys; the
// error is for a file that cannot be used.
func readArgv(path string) ([]string, []string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	var doc yaml.Node
	if err := yaml.NewDecoder(bytes.NewReader(data)).Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, nil, fmt.Errorf("no %q list", keyArgv)
		}
		line, _, _ := strings.Cut(err.Error(), "\n")
		return nil, nil, fmt.Errorf("invalid YAML: %s", line)
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, nil, fmt.Errorf("expected a mapping with the key %q", keyArgv)
	}
	var argv, warnings []string
	var found bool
	pairs := doc.Content[0].Content
	for i := 0; i+1 < len(pairs); i += 2 {
		key, value := pairs[i].Value, pairs[i+1]
		if key != keyArgv {
			warnings = append(warnings, fmt.Sprintf("%s: key %q ignored", path, key))
			continue
		}
		found = true
		if argv, err = ArgvList(value); err != nil {
			return nil, warnings, err
		}
	}
	if !found {
		return nil, warnings, fmt.Errorf("no %q list", keyArgv)
	}
	return argv, warnings, nil
}

// ArgvList checks that node is a non-empty list of strings whose first element
// is not empty. Shared by the hooks and events record readers so the two argv
// documents stay one contract.
func ArgvList(node *yaml.Node) ([]string, error) {
	if node.Kind != yaml.SequenceNode || len(node.Content) == 0 {
		return nil, fmt.Errorf("%q must be a non-empty list of strings", keyArgv)
	}
	argv := make([]string, len(node.Content))
	for i, n := range node.Content {
		if n.Kind != yaml.ScalarNode || n.Tag != "!!str" {
			return nil, fmt.Errorf("%q must be a list of strings", keyArgv)
		}
		argv[i] = n.Value
	}
	if argv[0] == "" {
		return nil, fmt.Errorf("the first element of %q must not be empty", keyArgv)
	}
	return argv, nil
}

func hookPath(root, name string) string       { return filepath.Join(root, dirName, name+fileExt) }
func legacyHookPath(root, name string) string { return filepath.Join(root, legacyDirName, name+fileExt) }

// Add writes context.d/<name>.yaml, replacing a provider of the same name, and
// best-effort removes any legacy hooks.d/<name>.yaml duplicate. argv is stored
// verbatim and argv[0] is not checked for existence: a missing binary shows as
// a warning at lookup time.
func Add(root, name string, argv []string) (Hook, error) {
	if !roles.ValidName(name) {
		return Hook{}, fmt.Errorf("invalid hook name %q", name)
	}
	if len(argv) == 0 || argv[0] == "" {
		return Hook{}, fmt.Errorf("a hook needs a command: argv must not be empty")
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(struct {
		Argv []string `yaml:"argv"`
	}{argv}); err != nil {
		return Hook{}, err
	}
	if err := enc.Close(); err != nil {
		return Hook{}, err
	}
	path := hookPath(root, name)
	if err := config.AtomicWrite(path, buf.Bytes()); err != nil {
		return Hook{}, fmt.Errorf("cannot write %s: %w", path, err)
	}
	_ = os.Remove(legacyHookPath(root, name))
	return Hook{Name: name, Argv: argv, Path: path}, nil
}

// Remove deletes context.d/<name>.yaml and/or legacy hooks.d/<name>.yaml; a
// hook absent from both directories is an error.
func Remove(root, name string) error {
	if !roles.ValidName(name) {
		return fmt.Errorf("invalid hook name %q", name)
	}
	removed := false
	for _, path := range []string{hookPath(root, name), legacyHookPath(root, name)} {
		err := os.Remove(path)
		if err == nil {
			removed = true
			continue
		}
		if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("cannot remove %s: %w", path, err)
		}
	}
	if !removed {
		return fmt.Errorf("hook %q does not exist", name)
	}
	return nil
}
