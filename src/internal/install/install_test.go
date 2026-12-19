package install

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sahil87/gig/internal/clis"
)

func writeFakeTool(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func sampleDef() *clis.Definition {
	return &clis.Definition{
		Name:    "sample",
		Start:   []string{"sample"},
		Process: &clis.Process{Binary: "sample"},
		Install: &clis.Install{
			Methods: []clis.InstallMethod{
				{
					Manager: clis.InstallManagerBrew,
					Install: []string{"brew", "install", "sample"},
					Upgrade: []string{"brew", "upgrade", "sample"},
				},
				{
					Manager: clis.InstallManagerNPM,
					Install: []string{"npm", "install", "-g", "sample"},
					Upgrade: []string{"npm", "install", "-g", "sample@latest"},
				},
			},
			ACPAdapter: &clis.ACPAdapterInstall{
				Binary: "sample-acp",
				Methods: []clis.InstallMethod{
					{
						Manager: clis.InstallManagerBrew,
						Install: []string{"brew", "install", "sample-acp"},
						Upgrade: []string{"brew", "upgrade", "sample-acp"},
					},
					{
						Manager: clis.InstallManagerNPM,
						Install: []string{"npm", "install", "-g", "sample-acp"},
						Upgrade: []string{"npm", "install", "-g", "sample-acp@latest"},
					},
				},
			},
		},
	}
}

func TestResolve_AutoSelectionAndOrder(t *testing.T) {
	t.Run("prefers first available method", func(t *testing.T) {
		bin := t.TempDir()
		writeFakeTool(t, bin, "brew", "exit 0")
		writeFakeTool(t, bin, "npm", "exit 0")
		t.Setenv("PATH", bin)

		res, err := Resolve(context.Background(), sampleDef(), Options{Action: ActionInstall, DryRun: true})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := Result{
			CLI:     "sample",
			Target:  TargetCLI,
			Binary:  "sample",
			Action:  ActionInstall,
			Manager: clis.InstallManagerBrew,
			Argv:    []string{"brew", "install", "sample"},
			DryRun:  true,
		}
		if !reflect.DeepEqual(res, want) {
			t.Errorf("got %+v, want %+v", res, want)
		}
	})

	t.Run("falls back to npm when brew missing", func(t *testing.T) {
		bin := t.TempDir()
		writeFakeTool(t, bin, "npm", "exit 0")
		t.Setenv("PATH", bin)

		res, err := Resolve(context.Background(), sampleDef(), Options{Action: ActionUpgrade})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Manager != clis.InstallManagerNPM || !reflect.DeepEqual(res.Argv, []string{"npm", "install", "-g", "sample@latest"}) {
			t.Errorf("got %+v, want npm upgrade", res)
		}
	})

	t.Run("skips method missing requested action", func(t *testing.T) {
		bin := t.TempDir()
		writeFakeTool(t, bin, "brew", "exit 0")
		writeFakeTool(t, bin, "npm", "exit 0")
		t.Setenv("PATH", bin)

		def := &clis.Definition{
			Name:  "partial",
			Start: []string{"partial"},
			Install: &clis.Install{
				Methods: []clis.InstallMethod{
					{Manager: clis.InstallManagerBrew, Install: []string{"brew", "install", "partial"}},
					{Manager: clis.InstallManagerNPM, Upgrade: []string{"npm", "install", "-g", "partial@latest"}},
				},
			},
		}
		up, err := Resolve(context.Background(), def, Options{Action: ActionUpgrade})
		if err != nil {
			t.Fatalf("upgrade err: %v", err)
		}
		if up.Manager != clis.InstallManagerNPM {
			t.Errorf("upgrade picked %q, want npm", up.Manager)
		}
		if up.Binary != "partial" {
			t.Errorf("binary fallback = %q, want partial", up.Binary)
		}

		inst, err := Resolve(context.Background(), def, Options{Action: ActionInstall})
		if err != nil {
			t.Fatalf("install err: %v", err)
		}
		if inst.Manager != clis.InstallManagerBrew {
			t.Errorf("install picked %q, want brew", inst.Manager)
		}
	})

	t.Run("errors when no manager on PATH", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		_, err := Resolve(context.Background(), sampleDef(), Options{Action: ActionInstall})
		if err == nil || !strings.Contains(err.Error(), "brew") || !strings.Contains(err.Error(), "npm") {
			t.Errorf("err = %v, want declared managers listed", err)
		}
	})
}

func TestResolve_ExplicitMethodAndACP(t *testing.T) {
	bin := t.TempDir()
	writeFakeTool(t, bin, "brew", "exit 0")
	writeFakeTool(t, bin, "npm", "exit 0")
	t.Setenv("PATH", bin)

	res, err := Resolve(context.Background(), sampleDef(), Options{Action: ActionInstall, Method: clis.InstallManagerNPM})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Manager != clis.InstallManagerNPM || res.Target != TargetCLI {
		t.Errorf("got %+v", res)
	}

	acpRes, err := Resolve(context.Background(), sampleDef(), Options{Action: ActionUpgrade, Method: clis.InstallManagerNPM, ACP: true, DryRun: true})
	if err != nil {
		t.Fatalf("unexpected acp error: %v", err)
	}
	wantACP := Result{
		CLI:     "sample",
		Target:  TargetACP,
		Binary:  "sample-acp",
		Action:  ActionUpgrade,
		Manager: clis.InstallManagerNPM,
		Argv:    []string{"npm", "install", "-g", "sample-acp@latest"},
		DryRun:  true,
	}
	if !reflect.DeepEqual(acpRes, wantACP) {
		t.Errorf("acp got %+v, want %+v", acpRes, wantACP)
	}

	// Undeclared method
	if _, err := Resolve(context.Background(), sampleDef(), Options{Action: ActionInstall, Method: clis.InstallManagerUV}); err == nil || !strings.Contains(err.Error(), "uv") || !strings.Contains(err.Error(), "brew") {
		t.Errorf("undeclared method err = %v", err)
	}

	// Method missing requested action
	noUp := &clis.Definition{
		Name:    "noup",
		Start:   []string{"noup"},
		Install: &clis.Install{Methods: []clis.InstallMethod{{Manager: clis.InstallManagerBrew, Install: []string{"brew", "install", "noup"}}}},
	}
	if _, err := Resolve(context.Background(), noUp, Options{Action: ActionUpgrade, Method: clis.InstallManagerBrew}); err == nil || !strings.Contains(err.Error(), "defines no upgrade command") {
		t.Errorf("missing action err = %v", err)
	}

	// Method unavailable on PATH
	t.Setenv("PATH", t.TempDir())
	if _, err := Resolve(context.Background(), sampleDef(), Options{Action: ActionInstall, Method: clis.InstallManagerBrew}); err == nil || !strings.Contains(err.Error(), "not available") {
		t.Errorf("unavailable err = %v", err)
	}

	// No ACP adapter
	native := &clis.Definition{
		Name:    "native",
		Start:   []string{"native"},
		Install: &clis.Install{Methods: []clis.InstallMethod{{Manager: clis.InstallManagerBrew, Install: []string{"brew", "install", "native"}}}},
	}
	if _, err := Resolve(context.Background(), native, Options{Action: ActionInstall, ACP: true}); err == nil || !strings.Contains(err.Error(), "no separate ACP adapter") {
		t.Errorf("no acp err = %v", err)
	}

	// No install methods at all
	bare := &clis.Definition{Name: "bare", Start: []string{"bare"}}
	if _, err := Resolve(context.Background(), bare, Options{Action: ActionInstall}); err == nil || !strings.Contains(err.Error(), "no install methods") {
		t.Errorf("no install err = %v", err)
	}
}

func TestResolve_CheckProbeAndScriptBinary(t *testing.T) {
	t.Run("custom check probe passes and fails", func(t *testing.T) {
		bin := t.TempDir()
		writeFakeTool(t, bin, "probe-fail", "exit 1")
		writeFakeTool(t, bin, "probe-ok", "exit 0")
		t.Setenv("PATH", bin)

		def := &clis.Definition{
			Name:  "checked",
			Start: []string{"checked"},
			Install: &clis.Install{
				Methods: []clis.InstallMethod{
					{Manager: clis.InstallManagerBrew, Check: []string{"probe-fail"}, Install: []string{"brew", "install", "checked"}},
					{Manager: clis.InstallManagerNPM, Check: []string{"probe-ok"}, Install: []string{"npm", "install", "-g", "checked"}},
				},
			},
		}
		res, err := Resolve(context.Background(), def, Options{Action: ActionInstall})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Manager != clis.InstallManagerNPM {
			t.Errorf("picked %q, want npm after brew check failed", res.Manager)
		}
	})

	t.Run("slow check probe respects context cancellation", func(t *testing.T) {
		bin := t.TempDir()
		writeFakeTool(t, bin, "slow-probe", "/bin/sleep 5")
		t.Setenv("PATH", bin)

		def := &clis.Definition{
			Name:  "slow",
			Start: []string{"slow"},
			Install: &clis.Install{
				Methods: []clis.InstallMethod{
					{Manager: clis.InstallManagerBrew, Check: []string{"slow-probe"}, Install: []string{"brew", "install", "slow"}},
				},
			},
		}
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		if _, err := Resolve(ctx, def, Options{Action: ActionInstall}); err == nil {
			t.Error("expected error when check probe times out")
		}
	})

	t.Run("script and binary probe actionArgv[0] when check omitted", func(t *testing.T) {
		bin := t.TempDir()
		writeFakeTool(t, bin, "my-installer", "exit 0")
		t.Setenv("PATH", bin)

		def := &clis.Definition{
			Name:  "scripted",
			Start: []string{"scripted"},
			Install: &clis.Install{
				Methods: []clis.InstallMethod{
					{Manager: clis.InstallManagerBinary, Install: []string{"missing-updater"}},
					{Manager: clis.InstallManagerScript, Install: []string{"my-installer", "--yes"}},
				},
			},
		}
		res, err := Resolve(context.Background(), def, Options{Action: ActionInstall})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Manager != clis.InstallManagerScript {
			t.Errorf("picked %q, want script", res.Manager)
		}

		// Fails cleanly when missing
		if _, err := Resolve(context.Background(), def, Options{Action: ActionInstall, Method: clis.InstallManagerBinary}); err == nil {
			t.Error("expected error for missing binary actionArgv[0]")
		}
	})
}

func TestExecute_DirectArgvAndExitCode(t *testing.T) {
	bin := t.TempDir()
	rec := filepath.Join(t.TempDir(), "argv")
	writeFakeTool(t, bin, "runner", `
printf '%s\n' "$@" > "`+rec+`"
echo "hello out"
echo "hello err" >&2
exit "${FAKE_EXIT:-0}"
`)
	t.Setenv("PATH", bin)

	res := Result{
		CLI:     "sample",
		Target:  TargetCLI,
		Binary:  "sample",
		Action:  ActionInstall,
		Manager: clis.InstallManagerScript,
		Argv:    []string{"runner", "arg with spaces", "$(not-expanded)"},
	}

	t.Run("exit 0 streams output and sets exit_code 0", func(t *testing.T) {
		t.Setenv("FAKE_EXIT", "0")
		var out, errb bytes.Buffer
		got, err := Execute(context.Background(), res, &out, &errb)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.ExitCode == nil || *got.ExitCode != 0 {
			t.Errorf("exit_code = %v, want 0", got.ExitCode)
		}
		if out.String() != "hello out\n" || errb.String() != "hello err\n" {
			t.Errorf("stdout=%q stderr=%q", out.String(), errb.String())
		}
		data, err := os.ReadFile(rec)
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != "arg with spaces\n$(not-expanded)\n" {
			t.Errorf("argv recorded = %q (shell expansion must not happen)", string(data))
		}
	})

	t.Run("non-zero exit returns ExitCode without error", func(t *testing.T) {
		t.Setenv("FAKE_EXIT", "7")
		var out, errb bytes.Buffer
		got, err := Execute(context.Background(), res, &out, &errb)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.ExitCode == nil || *got.ExitCode != 7 {
			t.Errorf("exit_code = %v, want 7", got.ExitCode)
		}
	})
}
