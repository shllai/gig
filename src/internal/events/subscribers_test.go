package events

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
)

func TestSubscriberPath(t *testing.T) {
	got := SubscriberPath("/tmp/gig-root", "hexokit")
	want := filepath.Join("/tmp/gig-root", "subscribers.d", "hexokit.yaml")
	if got != want {
		t.Errorf("SubscriberPath = %q, want %q", got, want)
	}
}

func TestValidateSubscriberArgv(t *testing.T) {
	valid := [][]string{
		{"xk", "agent", "hook", "--gig-event"},
		{"/usr/local/bin/my-hook", "{placeholder-kept-verbatim}"},
	}
	for _, argv := range valid {
		if err := ValidateSubscriberArgv(argv); err != nil {
			t.Errorf("ValidateSubscriberArgv(%v) unexpected error: %v", argv, err)
		}
	}

	invalid := [][]string{
		nil,
		{},
		{""},
		{"", "arg"},
		{"xk", "bad\narg"},
		{"xk", "bad\x00arg"},
		{"xk", "bad\x7farg"},
	}
	for _, argv := range invalid {
		err := ValidateSubscriberArgv(argv)
		if err == nil {
			t.Errorf("ValidateSubscriberArgv(%v) = nil, want error", argv)
			continue
		}
		if !IsUsage(err) {
			t.Errorf("ValidateSubscriberArgv(%v) error is not usage: %v", argv, err)
		}
	}
}

func TestValidateMoments(t *testing.T) {
	got, err := ValidateMoments([]string{"idle,turn_start", "idle", "session_start,subagent_end"})
	if err != nil {
		t.Fatalf("ValidateMoments unexpected error: %v", err)
	}
	want := []string{"session_start", "turn_start", "idle", "subagent_end"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ValidateMoments = %v, want %v (canonical vocabulary order)", got, want)
	}

	empty, err := ValidateMoments(nil)
	if err != nil || len(empty) != 0 {
		t.Errorf("ValidateMoments(nil) = (%v, %v), want empty nil err", empty, err)
	}

	for _, bad := range [][]string{
		{"bogus"},
		{"turn_start,"},
		{",idle"},
		{""},
		{"turn_start", "unknown_moment"},
	} {
		_, err := ValidateMoments(bad)
		if err == nil {
			t.Errorf("ValidateMoments(%v) = nil, want error", bad)
			continue
		}
		if !IsUsage(err) {
			t.Errorf("ValidateMoments(%v) error is not usage: %v", bad, err)
		}
	}
}

func TestSubscribersReadWriteRemoveFailOpen(t *testing.T) {
	root := t.TempDir()

	// Missing directory returns empty slice with no warnings.
	subs, warns := ReadSubscribers(root)
	if len(subs) != 0 || len(warns) != 0 {
		t.Fatalf("missing dir: subs=%v warns=%v, want both empty", subs, warns)
	}

	// Write two subscribers out of alphabetical order.
	if err := WriteSubscriber(root, "tu", Subscriber{
		Argv:    []string{"tu", "hook"},
		Moments: []string{"idle"},
		CLIs:    []string{"codex"},
	}); err != nil {
		t.Fatalf("WriteSubscriber(tu): %v", err)
	}
	if err := WriteSubscriber(root, "hexokit", Subscriber{
		Argv: []string{"xk", "agent", "hook", "--gig-event"},
	}); err != nil {
		t.Fatalf("WriteSubscriber(hexokit): %v", err)
	}

	// Idempotent replace for hexokit.
	if err := WriteSubscriber(root, "hexokit", Subscriber{
		Argv:    []string{"xk", "agent", "hook", "--gig-event", "--v2"},
		Moments: []string{"turn_start", "idle"},
		CLIs:    []string{"claude"},
	}); err != nil {
		t.Fatalf("WriteSubscriber(hexokit replace): %v", err)
	}

	// Add ignored entries (directory, dotfile, non-.yaml) and broken entries (bad YAML, missing argv, FIFO).
	subDir := filepath.Join(root, "subscribers.d")
	if err := os.MkdirAll(filepath.Join(subDir, "nested.yaml"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, ".hidden.yaml"), []byte("argv: [true]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "notes.txt"), []byte("not yaml"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "broken.yaml"), []byte("{{not valid yaml"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "badmoment.yaml"), []byte("argv: [true]\nmoments: [nope]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fifoPath := filepath.Join(subDir, "pipe.yaml")
	if err := syscall.Mkfifo(fifoPath, 0o644); err != nil {
		t.Fatal(err)
	}

	subs, warns = ReadSubscribers(root)
	if len(subs) != 2 {
		t.Fatalf("ReadSubscribers len = %d (%+v), want 2; warns=%v", len(subs), subs, warns)
	}
	if subs[0].Tool != "hexokit" || subs[1].Tool != "tu" {
		t.Errorf("ReadSubscribers order = [%s, %s], want [hexokit, tu]", subs[0].Tool, subs[1].Tool)
	}
	if !reflect.DeepEqual(subs[0].Argv, []string{"xk", "agent", "hook", "--gig-event", "--v2"}) {
		t.Errorf("hexokit argv = %v", subs[0].Argv)
	}
	if !reflect.DeepEqual(subs[0].Moments, []string{"turn_start", "idle"}) || !reflect.DeepEqual(subs[0].CLIs, []string{"claude"}) {
		t.Errorf("hexokit filters = moments:%v clis:%v", subs[0].Moments, subs[0].CLIs)
	}
	if len(warns) != 3 {
		t.Errorf("warns len = %d (%v), want 3 (broken, badmoment, pipe)", len(warns), warns)
	}

	// RemoveSubscriber returns true once, then false.
	removed, err := RemoveSubscriber(root, "hexokit")
	if err != nil || !removed {
		t.Fatalf("RemoveSubscriber(hexokit) = (%v, %v), want (true, nil)", removed, err)
	}
	removed, err = RemoveSubscriber(root, "hexokit")
	if err != nil || removed {
		t.Fatalf("RemoveSubscriber(hexokit) second = (%v, %v), want (false, nil)", removed, err)
	}
}

func TestSubscribersStatusAndRelayInstalled(t *testing.T) {
	root := t.TempDir()
	if RelayInstalled(root) {
		t.Error("RelayInstalled = true when events.d/gig.yaml absent, want false")
	}
	if err := WriteRecord(root, "gig", []string{"/usr/local/bin/gig", "hooks", "emit"}); err != nil {
		t.Fatal(err)
	}
	if !RelayInstalled(root) {
		t.Error("RelayInstalled = false when events.d/gig.yaml present, want true")
	}

	binDir := t.TempDir()
	goodBin := filepath.Join(binDir, "good-sub")
	if err := os.WriteFile(goodBin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := WriteSubscriber(root, "alpha", Subscriber{Argv: []string{goodBin}}); err != nil {
		t.Fatal(err)
	}
	if err := WriteSubscriber(root, "beta", Subscriber{Argv: []string{"definitely-missing-sub-cmd-xyz"}}); err != nil {
		t.Fatal(err)
	}

	rows, warns := SubscribersStatus(root)
	if len(warns) != 0 {
		t.Errorf("unexpected warnings: %v", warns)
	}
	if len(rows) != 2 {
		t.Fatalf("SubscribersStatus len = %d, want 2", len(rows))
	}
	if rows[0].Tool != "alpha" || !rows[0].Runnable || rows[0].Detail != "" {
		t.Errorf("alpha status = %+v", rows[0])
	}
	if rows[0].Moments == nil || rows[0].CLIs == nil {
		t.Errorf("alpha moments/clis must be non-nil slices, got %v / %v", rows[0].Moments, rows[0].CLIs)
	}
	if rows[1].Tool != "beta" || rows[1].Runnable || !strings.Contains(rows[1].Detail, "definitely-missing-sub-cmd-xyz") {
		t.Errorf("beta status = %+v", rows[1])
	}
}
