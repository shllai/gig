package events

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveGigBinaryPreservesSymlink(t *testing.T) {
	realDir := t.TempDir()
	realBin := filepath.Join(realDir, "gig-real")
	if err := os.WriteFile(realBin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	linkDir := t.TempDir()
	linkBin := filepath.Join(linkDir, "gig")
	if err := os.Symlink(realBin, linkBin); err != nil {
		t.Fatal(err)
	}

	got, err := resolveGigBinary("gig", func(name string) (string, error) {
		if name == "gig" {
			return linkBin, nil
		}
		return "", os.ErrNotExist
	}, func() (string, error) {
		return realBin, nil
	})
	if err != nil {
		t.Fatalf("resolveGigBinary unexpected error: %v", err)
	}
	if got != linkBin {
		t.Errorf("resolveGigBinary = %q, want symlink path %q (must not EvalSymlinks to %q)", got, linkBin, realBin)
	}

	// Relative LookPath result is converted with filepath.Abs without EvalSymlinks.
	relGot, err := resolveGigBinary("./gig", func(string) (string, error) {
		return "bin/gig", nil
	}, os.Executable)
	if err != nil {
		t.Fatalf("resolveGigBinary relative unexpected error: %v", err)
	}
	wantAbs, _ := filepath.Abs("bin/gig")
	if relGot != wantAbs {
		t.Errorf("resolveGigBinary relative = %q, want %q", relGot, wantAbs)
	}

	// Falls back to os.Executable when LookPath fails.
	fbGot, err := resolveGigBinary("gig", func(string) (string, error) {
		return "", os.ErrNotExist
	}, func() (string, error) {
		return realBin, nil
	})
	if err != nil || fbGot != realBin {
		t.Errorf("resolveGigBinary fallback = (%q, %v), want (%q, nil)", fbGot, err, realBin)
	}
}
