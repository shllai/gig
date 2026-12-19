package mcp

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/sahil87/gig/internal/clis"
	"github.com/sahil87/gig/internal/config"
)

// DotDotPathError reports an MCP path whose expanded form contains a `..`
// component.
type DotDotPathError struct {
	Path string
}

func (e *DotDotPathError) Error() string {
	return fmt.Sprintf("%s: \"..\" is not allowed in an mcp path", e.Path)
}

// ExpandMCPPath expands def.MCP.Path at call time and refuses any expanded path
// containing a `..` component.
func ExpandMCPPath(def *clis.Definition) (string, error) {
	if def.MCP == nil {
		return "", fmt.Errorf("CLI %q has no MCP configuration", def.Name)
	}
	path, err := clis.ExpandSkillDir(def.MCP.Path)
	if err != nil {
		return "", err
	}
	if slices.Contains(pathComponents(path), "..") {
		return path, &DotDotPathError{Path: path}
	}
	return path, nil
}

func pathComponents(p string) []string {
	p = filepath.ToSlash(p)
	p = strings.TrimPrefix(p, "/")
	if p == "" {
		return nil
	}
	return strings.Split(p, "/")
}

// readConfig safely reads a config file, refusing symlinks, FIFOs,
// directories, devices, and files larger than MaxConfigSize without blocking.
func readConfig(path string) (body string, exists bool, err error) {
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", false, nil
		}
		return "", false, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", true, fmt.Errorf("%s is a symlink; refusing", path)
	}
	if !info.Mode().IsRegular() {
		return "", true, fmt.Errorf("%s is not a regular file", path)
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", false, nil
		}
		return "", true, err
	}
	defer f.Close()
	finfo, err := f.Stat()
	if err != nil {
		return "", true, err
	}
	if !finfo.Mode().IsRegular() {
		return "", true, fmt.Errorf("%s is not a regular file", path)
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxConfigSize+1))
	if err != nil {
		return "", true, err
	}
	if len(data) > MaxConfigSize {
		return "", true, fmt.Errorf("%s is larger than %d bytes", path, MaxConfigSize)
	}
	return string(data), true, nil
}

func refuseOversize(path string, data []byte) error {
	if len(data) > MaxConfigSize {
		return fmt.Errorf("writing %s would make it larger than %d bytes; refusing", path, MaxConfigSize)
	}
	return nil
}

func atomicWrite(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".gig-mcp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	cleanup := func() { _ = os.Remove(name) }
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(name, path); err != nil {
		cleanup()
		return err
	}
	return nil
}

func lockDir() (string, error) {
	state, err := config.StateDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(state, "mcp-locks"), nil
}

func withConfigLock(path string, fn func() error) error {
	dir, err := lockDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("cannot create the mcp lock directory %s: %w", dir, err)
	}
	sum := sha256.Sum256([]byte(filepath.Clean(path)))
	lockPath := filepath.Join(dir, fmt.Sprintf("%x.lock", sum))
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return fmt.Errorf("cannot open the mcp lock %s: %w", lockPath, err)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return fmt.Errorf("cannot lock %s: %w", path, err)
	}
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return fn()
}

// withConfig executes an edit on path under an advisory lock (unless dryRun),
// refusing symlinks, non-regular files, and oversized writes.
func withConfig(path string, dryRun bool, defaultMode os.FileMode, edit func(cur []byte, exists bool) (next []byte, err error)) (changed bool, err error) {
	run := func() error {
		cur, exists, err := readConfig(path)
		if err != nil {
			return err
		}
		next, err := edit([]byte(cur), exists)
		if err != nil {
			return err
		}
		if string(next) == cur && (exists || len(next) == 0) {
			changed = false
			return nil
		}
		changed = true
		if err := refuseOversize(path, next); err != nil {
			return err
		}
		if dryRun {
			return nil
		}
		mode := defaultMode
		if exists {
			if info, serr := os.Lstat(path); serr == nil {
				if info.Mode()&os.ModeSymlink != 0 {
					return fmt.Errorf("%s is a symlink; refusing", path)
				}
				mode = info.Mode().Perm()
			}
		}
		return atomicWrite(path, next, mode)
	}
	if dryRun {
		err = run()
	} else {
		err = withConfigLock(path, run)
	}
	return changed, err
}
