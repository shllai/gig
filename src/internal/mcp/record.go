package mcp

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/sahil87/gig/internal/clis"
	"github.com/sahil87/gig/internal/config"
)

const (
	recordDirName = "mcp.d"
	recordExt     = ".yaml"
)

// ToolRecord holds one tool's registered MCP servers in mcp.d/<tool>.yaml.
type ToolRecord struct {
	Servers map[string]ServerSpec `yaml:"servers"`
}

// RecordPath returns where tool's MCP registration record lives under root.
func RecordPath(root, tool string) string {
	return filepath.Join(root, recordDirName, tool+recordExt)
}

// ReadRecords reads all mcp.d/<tool>.yaml records, skipping unreadable or
// malformed files with warnings (fail-open).
func ReadRecords(root string) (map[string]ToolRecord, []string) {
	out := map[string]ToolRecord{}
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
		tool := strings.TrimSuffix(f.Name(), recordExt)
		path := filepath.Join(dir, f.Name())
		rec, err := readRecord(path)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("skipping %s: %v", path, err))
			continue
		}
		out[tool] = rec
	}
	return out, warnings
}

func readRecord(path string) (ToolRecord, error) {
	body, exists, err := readConfig(path)
	if err != nil {
		return ToolRecord{}, err
	}
	if !exists || strings.TrimSpace(body) == "" {
		return ToolRecord{}, errors.New("empty record")
	}
	var rec ToolRecord
	dec := yaml.NewDecoder(bytes.NewReader([]byte(body)))
	dec.KnownFields(true)
	if err := dec.Decode(&rec); err != nil && !errors.Is(err, io.EOF) {
		line, _, _ := strings.Cut(err.Error(), "\n")
		return ToolRecord{}, fmt.Errorf("invalid YAML: %s", line)
	}
	if len(rec.Servers) == 0 {
		return ToolRecord{}, errors.New("no servers in record")
	}
	for name, spec := range rec.Servers {
		if !ValidServerName(name) {
			return ToolRecord{}, fmt.Errorf("invalid server name %q", name)
		}
		if err := validateSpec(spec); err != nil {
			return ToolRecord{}, fmt.Errorf("server %q: %w", name, err)
		}
	}
	return rec, nil
}

func validateSpec(spec ServerSpec) error {
	switch spec.Transport {
	case TransportStdio:
		if err := ValidateArgv(spec.Argv); err != nil {
			return err
		}
	case TransportHTTP:
		if _, err := ValidateURL(spec.URL); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unknown transport %q", spec.Transport)
	}
	for k, v := range spec.Env {
		if !envKeyRE.MatchString(k) {
			return fmt.Errorf("invalid env key %q", k)
		}
		if !clis.IsEnvRef(v) && !clis.IsEnvToggle(v) {
			return fmt.Errorf("env %s must be a $NAME reference or boolean toggle", k)
		}
	}
	return nil
}

// UpsertRecord atomically writes or updates one server in mcp.d/<tool>.yaml.
func UpsertRecord(root, tool, name string, spec ServerSpec) error {
	path := RecordPath(root, tool)
	rec := ToolRecord{Servers: map[string]ServerSpec{}}
	if existing, err := readRecord(path); err == nil {
		rec = existing
	}
	rec.Servers[name] = spec
	return writeRecord(path, rec)
}

func writeRecord(path string, rec ToolRecord) error {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(rec); err != nil {
		return err
	}
	if err := enc.Close(); err != nil {
		return err
	}
	return config.AtomicWrite(path, buf.Bytes())
}

// RemoveFromRecord removes name (or all servers when name == "") from
// mcp.d/<tool>.yaml, deleting the file if it becomes empty.
func RemoveFromRecord(root, tool, name string) (updated bool, deletedFile bool, err error) {
	path := RecordPath(root, tool)
	if name == "" {
		err := os.Remove(path)
		if errors.Is(err, os.ErrNotExist) {
			return false, false, nil
		}
		if err != nil {
			return false, false, err
		}
		return true, true, nil
	}
	rec, err := readRecord(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, false, nil
		}
		// If file does not exist, readRecord returns "empty record" when !exists;
		// check Lstat to distinguish missing vs malformed.
		if _, lerr := os.Lstat(path); errors.Is(lerr, os.ErrNotExist) {
			return false, false, nil
		}
		return false, false, err
	}
	if _, ok := rec.Servers[name]; !ok {
		return false, false, nil
	}
	delete(rec.Servers, name)
	if len(rec.Servers) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return false, false, err
		}
		return true, true, nil
	}
	if err := writeRecord(path, rec); err != nil {
		return false, false, err
	}
	return true, false, nil
}
