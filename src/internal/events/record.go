package events

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/sahil87/gig/internal/config"
	"github.com/sahil87/gig/internal/hooks"
)

const (
	recordDirName           = "events.d"
	recordExt               = ".yaml"
	recordKeyArgv           = "argv"
	recordKeyConfigEnabled  = "codex_config_enabled"
	recordKeyConfigPrevious = "codex_config_prev"
)

// Record is one tool's registration stored in events.d/<tool>.yaml.
type Record struct {
	Argv               []string `yaml:"argv"`
	CodexConfigEnabled bool     `yaml:"codex_config_enabled,omitempty"`
	CodexConfigPrev    string   `yaml:"codex_config_prev,omitempty"`
}

// RecordPath is where a tool's install registration lives under root.
func RecordPath(root, tool string) string {
	return filepath.Join(root, recordDirName, tool+recordExt)
}

// ReadRecords reads every events.d record, mapping tool to its argv. Reading is
// fail-open: a missing directory is empty, and an unreadable or malformed file
// (including a non-regular one, which is refused without blocking) is skipped
// with a warning.
func ReadRecords(root string) (map[string][]string, []string) {
	full, warnings := ReadFullRecords(root)
	out := make(map[string][]string, len(full))
	for name, rec := range full {
		out[name] = rec.Argv
	}
	return out, warnings
}

// ReadFullRecords reads every events.d record with ownership metadata.
func ReadFullRecords(root string) (map[string]Record, []string) {
	out := map[string]Record{}
	dir := filepath.Join(root, recordDirName)
	files, err := os.ReadDir(dir)
	if err != nil {
		return out, nil
	}
	var warnings []string
	for _, f := range files {
		if f.IsDir() || !strings.HasSuffix(f.Name(), recordExt) || strings.HasPrefix(f.Name(), ".") {
			continue
		}
		name := strings.TrimSuffix(f.Name(), recordExt)
		path := filepath.Join(dir, f.Name())
		rec, err := readFullRecord(path)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("skipping %s: %v", path, err))
			continue
		}
		out[name] = rec
	}
	return out, warnings
}

func readFullRecord(path string) (Record, error) {
	// A FIFO or oversized file at a record's name is refused without blocking,
	// the same way a config file is.
	body, exists, err := readConfig(path)
	if err != nil {
		return Record{}, err
	}
	if !exists || strings.TrimSpace(body) == "" {
		return Record{}, fmt.Errorf("no %q list", recordKeyArgv)
	}
	var doc yaml.Node
	if err := yaml.NewDecoder(bytes.NewReader([]byte(body))).Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return Record{}, fmt.Errorf("no %q list", recordKeyArgv)
		}
		line, _, _ := strings.Cut(err.Error(), "\n")
		return Record{}, fmt.Errorf("invalid YAML: %s", line)
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return Record{}, fmt.Errorf("expected a mapping with the key %q", recordKeyArgv)
	}
	var rec Record
	var hasArgv bool
	pairs := doc.Content[0].Content
	for i := 0; i+1 < len(pairs); i += 2 {
		switch pairs[i].Value {
		case recordKeyArgv:
			argv, err := hooks.ArgvList(pairs[i+1])
			if err != nil {
				return Record{}, err
			}
			rec.Argv = argv
			hasArgv = true
		case recordKeyConfigEnabled:
			_ = pairs[i+1].Decode(&rec.CodexConfigEnabled)
		case recordKeyConfigPrevious:
			_ = pairs[i+1].Decode(&rec.CodexConfigPrev)
		}
	}
	if !hasArgv {
		return Record{}, fmt.Errorf("no %q list", recordKeyArgv)
	}
	return rec, nil
}

// WriteRecord stores tool's argv atomically.
func WriteRecord(root, tool string, argv []string) error {
	return WriteFullRecord(root, tool, Record{Argv: argv})
}

// WriteFullRecord stores tool's full registration record atomically.
func WriteFullRecord(root, tool string, rec Record) error {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(rec); err != nil {
		return err
	}
	if err := enc.Close(); err != nil {
		return err
	}
	return config.AtomicWrite(RecordPath(root, tool), buf.Bytes())
}

// RemoveRecord deletes tool's record; it reports whether a file was removed.
func RemoveRecord(root, tool string) (bool, error) {
	err := os.Remove(RecordPath(root, tool))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}
