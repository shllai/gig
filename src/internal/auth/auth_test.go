package auth

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sahil87/gig/internal/clis"
)

func alwaysInstalled(*clis.Definition) bool { return true }
func neverInstalled(*clis.Definition) bool  { return false }

func writeExec(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCheckOne_NotInstalledAndUnknown(t *testing.T) {
	def := &clis.Definition{
		Name: "claude",
		Auth: &clis.Auth{
			Check: &clis.AuthCheck{Env: []string{"GIG_AUTH_TEST_KEY"}},
			Login: []string{"claude", "auth", "login"},
		},
	}
	got := CheckOne(context.Background(), def, neverInstalled)
	want := Result{
		CLI:       "claude",
		Installed: false,
		Status:    StatusNotInstalled,
		Login:     []string{"claude", "auth", "login"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("not_installed = %+v, want %+v", got, want)
	}

	for _, emptyAuth := range []*clis.Auth{
		nil,
		{},
		{Check: &clis.AuthCheck{}, Login: []string{"x", "login"}},
	} {
		d := &clis.Definition{Name: "x", Auth: emptyAuth}
		g := CheckOne(context.Background(), d, alwaysInstalled)
		if !g.Installed || g.Status != StatusUnknown || g.Method != "" {
			t.Errorf("unknown (%+v) = %+v", emptyAuth, g)
		}
	}
}

func TestCheckOne_EnvFileAndArgv(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GIG_AUTH_ENV_A", "")

	t.Run("env ready", func(t *testing.T) {
		t.Setenv("GIG_AUTH_ENV_A", "SUPER_SECRET_ENV_999")
		def := &clis.Definition{
			Name: "a",
			Auth: &clis.Auth{Check: &clis.AuthCheck{Env: []string{"GIG_AUTH_ENV_A"}}},
		}
		got := CheckOne(context.Background(), def, alwaysInstalled)
		if got.Status != StatusReady || got.Method != MethodEnv {
			t.Fatalf("got = %+v, want ready via env", got)
		}
		raw, _ := json.Marshal(got)
		if strings.Contains(string(raw), "SUPER_SECRET_ENV_999") {
			t.Error("env secret value leaked into Result")
		}
	})

	t.Run("file regular size > 0 vs zero-byte and directory", func(t *testing.T) {
		cred := filepath.Join(home, ".cred.json")
		def := &clis.Definition{
			Name: "f",
			Auth: &clis.Auth{Check: &clis.AuthCheck{Files: []string{"~/.cred.json"}}},
		}
		// Missing file -> unauthenticated.
		if got := CheckOne(context.Background(), def, alwaysInstalled); got.Status != StatusUnauthenticated || got.Method != "" {
			t.Errorf("missing file: %+v", got)
		}
		// 0-byte file -> unauthenticated.
		if err := os.WriteFile(cred, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if got := CheckOne(context.Background(), def, alwaysInstalled); got.Status != StatusUnauthenticated {
			t.Errorf("0-byte file: %+v, want unauthenticated", got)
		}
		// Directory at file path -> unauthenticated.
		dirPath := filepath.Join(home, ".creddir")
		if err := os.MkdirAll(dirPath, 0o700); err != nil {
			t.Fatal(err)
		}
		dirDef := &clis.Definition{Name: "d", Auth: &clis.Auth{Check: &clis.AuthCheck{Files: []string{"~/.creddir"}}}}
		if got := CheckOne(context.Background(), dirDef, alwaysInstalled); got.Status != StatusUnauthenticated {
			t.Errorf("directory path: %+v, want unauthenticated", got)
		}
		// Non-empty regular file -> ready (and contents never read or returned).
		if err := os.WriteFile(cred, []byte("SUPER_SECRET_TOKEN_12345"), 0o600); err != nil {
			t.Fatal(err)
		}
		got := CheckOne(context.Background(), def, alwaysInstalled)
		if got.Status != StatusReady || got.Method != MethodFile {
			t.Errorf("non-empty file: %+v, want ready via file", got)
		}
		raw, _ := json.Marshal(got)
		if strings.Contains(string(raw), "SUPER_SECRET_TOKEN_12345") {
			t.Error("file secret leaked into Result")
		}
	})

	t.Run("argv exit 0 vs nonzero and discarded output", func(t *testing.T) {
		bin := t.TempDir()
		okBin := writeExec(t, bin, "okauth", "echo STDOUT_SECRET_67890\necho STDERR_SECRET_ABCDE >&2\nexit 0\n")
		failBin := writeExec(t, bin, "failauth", "echo STDOUT_SECRET_67890\necho STDERR_SECRET_ABCDE >&2\nexit 1\n")

		okDef := &clis.Definition{Name: "ok", Auth: &clis.Auth{Check: &clis.AuthCheck{Argv: []string{okBin}}}}
		got := CheckOne(context.Background(), okDef, alwaysInstalled)
		if got.Status != StatusReady || got.Method != MethodArgv {
			t.Errorf("argv exit 0: %+v, want ready via argv", got)
		}

		failDef := &clis.Definition{Name: "fail", Auth: &clis.Auth{Check: &clis.AuthCheck{Argv: []string{failBin}}, Login: []string{"fail", "login"}}}
		gotFail := CheckOne(context.Background(), failDef, alwaysInstalled)
		if gotFail.Status != StatusUnauthenticated || gotFail.Method != "" {
			t.Errorf("argv exit 1: %+v, want unauthenticated", gotFail)
		}
		raw, _ := json.Marshal([]Result{got, gotFail})
		if strings.Contains(string(raw), "STDOUT_SECRET_67890") || strings.Contains(string(raw), "STDERR_SECRET_ABCDE") {
			t.Error("argv output leaked into Result")
		}
	})

	t.Run("evaluation order skips argv when env or file succeeds", func(t *testing.T) {
		bin := t.TempDir()
		marker := filepath.Join(t.TempDir(), "ran")
		probe := writeExec(t, bin, "probe", "touch "+marker+"\nexit 1\n")

		def := &clis.Definition{
			Name: "ordered",
			Auth: &clis.Auth{Check: &clis.AuthCheck{
				Env:   []string{"GIG_AUTH_ORDER_ENV"},
				Files: []string{"~/.order-cred"},
				Argv:  []string{probe},
			}},
		}
		t.Setenv("GIG_AUTH_ORDER_ENV", "1")
		if got := CheckOne(context.Background(), def, alwaysInstalled); got.Status != StatusReady || got.Method != MethodEnv {
			t.Fatalf("env order: %+v", got)
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatal("argv ran even though env check already succeeded")
		}

		t.Setenv("GIG_AUTH_ORDER_ENV", "")
		if err := os.WriteFile(filepath.Join(home, ".order-cred"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := CheckOne(context.Background(), def, alwaysInstalled); got.Status != StatusReady || got.Method != MethodFile {
			t.Fatalf("file order: %+v", got)
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatal("argv ran even though file check already succeeded")
		}
	})
}

func TestCheckOne_ArgvTimeoutKillsProcessGroup(t *testing.T) {
	bin := t.TempDir()
	// Spawn a background child holding stdout open and sleep past 3s.
	slow := writeExec(t, bin, "slowauth", "sleep 15 &\nsleep 15\n")
	def := &clis.Definition{Name: "slow", Auth: &clis.Auth{Check: &clis.AuthCheck{Argv: []string{slow}}}}

	start := time.Now()
	got := CheckOne(context.Background(), def, alwaysInstalled)
	elapsed := time.Since(start)
	if got.Status != StatusUnauthenticated || got.Method != "" {
		t.Errorf("slow argv = %+v, want unauthenticated", got)
	}
	if elapsed > 5*time.Second {
		t.Errorf("CheckOne took %v, want <= ~3s timeout", elapsed)
	}
}

func TestCheckAll_ConcurrentPreservesOrder(t *testing.T) {
	bin := t.TempDir()
	s1 := writeExec(t, bin, "s1", "sleep 1\nexit 0\n")
	s2 := writeExec(t, bin, "s2", "sleep 1\nexit 1\n")
	defs := []*clis.Definition{
		{Name: "first", Auth: &clis.Auth{Check: &clis.AuthCheck{Argv: []string{s1}}}},
		{Name: "second", Auth: &clis.Auth{Check: &clis.AuthCheck{Argv: []string{s2}}}},
	}
	start := time.Now()
	res := CheckAll(context.Background(), defs, alwaysInstalled)
	elapsed := time.Since(start)
	if len(res) != 2 || res[0].CLI != "first" || res[0].Status != StatusReady || res[1].CLI != "second" || res[1].Status != StatusUnauthenticated {
		t.Fatalf("res = %+v", res)
	}
	if elapsed > 1800*time.Millisecond {
		t.Errorf("CheckAll took %v, expected concurrent execution (~1s)", elapsed)
	}
}

func TestCheckOne_InconclusiveMissIsUnknown(t *testing.T) {
	t.Setenv("FAKE_AUTH_KEY", "")
	def := &clis.Definition{Name: "x", Auth: &clis.Auth{Check: &clis.AuthCheck{Env: []string{"FAKE_AUTH_KEY"}, Inconclusive: true}}}
	installed := func(*clis.Definition) bool { return true }
	if got := CheckOne(context.Background(), def, installed).Status; got != StatusUnknown {
		t.Errorf("miss = %q, want %q", got, StatusUnknown)
	}
	t.Setenv("FAKE_AUTH_KEY", "k")
	if got := CheckOne(context.Background(), def, installed).Status; got != StatusReady {
		t.Errorf("hit = %q, want %q", got, StatusReady)
	}
}
