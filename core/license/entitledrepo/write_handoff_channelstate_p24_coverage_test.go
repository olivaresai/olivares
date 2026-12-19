// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package entitledrepo

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBindCommandChannelCommandAndOneLineP24(t *testing.T) {
	t.Parallel()

	if got := BindCommand(""); !strings.Contains(got, "--data-dir "+DefaultDataDir) {
		t.Fatalf("BindCommand(\"\") = %q, want DefaultDataDir %q", got, DefaultDataDir)
	}
	if got := BindCommand("  /srv/olivares  "); !strings.Contains(got, "--data-dir /srv/olivares") {
		t.Fatalf("BindCommand(custom) = %q, want /srv/olivares", got)
	}

	cmdTests := []struct {
		action     string
		wantAction string
		wantCmd    string
		wantThen   string
	}{
		{ChannelActionWayBack, ChannelActionWayBack, WayBackCommand, WayBackThen},
		{ChannelActionBind, ChannelActionBind, BindCommand("/data"), BindThen},
		{ChannelActionRetry, ChannelActionRetry, RetryCommand, RetryThen},
		{"", ChannelActionRetry, RetryCommand, RetryThen},
		{"unknown", ChannelActionInspect, InspectCommand, InspectThen},
	}
	for _, tc := range cmdTests {
		act, cmd, then := ChannelCommand(tc.action, "/data")
		if act != tc.wantAction || cmd != tc.wantCmd || then != tc.wantThen {
			t.Fatalf("ChannelCommand(%q) = (%q, %q, %q), want (%q, %q, %q)",
				tc.action, act, cmd, then, tc.wantAction, tc.wantCmd, tc.wantThen)
		}
	}

	for _, a := range []string{"", ChannelActionRetry, ChannelActionBind, ChannelActionWayBack} {
		if !validRecordedAction(a) {
			t.Fatalf("validRecordedAction(%q) = false, want true", a)
		}
	}
	for _, a := range []string{ChannelActionInspect, "delete_all"} {
		if validRecordedAction(a) {
			t.Fatalf("validRecordedAction(%q) = true, want false", a)
		}
	}

	// OneLine collapses whitespace, redacts /ctx/<token>, and bounds to 600 bytes + ellipsis.
	raw := "failed\tfetching\nhttps://repo.example/dnf/v1/ctx/secret-ctx-token/repodata"
	got := OneLine(raw)
	if strings.Contains(got, "secret-ctx-token") || !strings.Contains(got, "/ctx/…") {
		t.Fatalf("OneLine() did not redact channel context: %q", got)
	}
	if strings.ContainsAny(got, "\n\t") {
		t.Fatalf("OneLine() left control whitespace: %q", got)
	}
	longInput := strings.Repeat("a", 700)
	gotLong := OneLine(longInput)
	if !strings.HasSuffix(gotLong, "…") || len(gotLong) != 600+len("…") {
		t.Fatalf("OneLine(long) len=%d suffix=%q, want 600+ellipsis", len(gotLong), gotLong[len(gotLong)-4:])
	}
}

func TestChannelStateRecordReadAndClearP24(t *testing.T) {
	t.Parallel()

	// Empty dataDir returns nil, nil.
	if st, err := ReadChannelState("   "); err != nil || st != nil {
		t.Fatalf("ReadChannelState(blank) = (%+v, %v), want (nil, nil)", st, err)
	}

	dataDir := t.TempDir()
	// Missing public directory: Read returns nil, Clear returns nil.
	if st, err := ReadChannelState(dataDir); err != nil || st != nil {
		t.Fatalf("ReadChannelState(missing public) = (%+v, %v), want (nil, nil)", st, err)
	}
	if err := ClearChannelState(dataDir); err != nil {
		t.Fatalf("ClearChannelState(missing public) = %v, want nil", err)
	}

	if err := os.Mkdir(filepath.Join(dataDir, channelStateDir), 0o755); err != nil {
		t.Fatalf("Mkdir public: %v", err)
	}

	// Unknown action is refused before writing.
	t0 := time.Date(2026, time.June, 1, 10, 0, 0, 500_000_000, time.UTC)
	if _, err := RecordChannelState(dataDir, ChannelState{State: ChannelUnreadable, Action: "bogus"}, t0); err == nil {
		t.Fatal("RecordChannelState(unknown action) = nil error, want error")
	}

	// First record sets Since and CheckedAt truncated to whole seconds.
	first, err := RecordChannelState(dataDir, ChannelState{
		State:  ChannelNotRenewed,
		Action: ChannelActionBind,
		Reason: "unbound\nserver",
	}, t0)
	if err != nil {
		t.Fatalf("RecordChannelState(first) unexpected error: %v", err)
	}
	wantT0 := t0.Truncate(time.Second)
	if !first.Since.Equal(wantT0) || !first.CheckedAt.Equal(wantT0) {
		t.Fatalf("first timestamps = (since=%v, checked=%v), want %v", first.Since, first.CheckedAt, wantT0)
	}
	if first.Reason != "unbound server" || first.Command != BindCommand(dataDir) {
		t.Fatalf("first state = %+v", first)
	}

	// Second record preserves original Since while advancing CheckedAt.
	t1 := t0.Add(6 * time.Hour)
	second, err := RecordChannelState(dataDir, ChannelState{
		State:  ChannelUnreadable,
		Action: ChannelActionRetry,
		Reason: "503 upstream",
	}, t1)
	if err != nil {
		t.Fatalf("RecordChannelState(second) unexpected error: %v", err)
	}
	if !second.Since.Equal(wantT0) || !second.CheckedAt.Equal(t1.Truncate(time.Second)) {
		t.Fatalf("second timestamps = (since=%v, checked=%v), want (%v, %v)",
			second.Since, second.CheckedAt, wantT0, t1.Truncate(time.Second))
	}

	readBack, err := ReadChannelState(dataDir)
	if err != nil || readBack == nil {
		t.Fatalf("ReadChannelState() = (%+v, %v), want state", readBack, err)
	}
	if readBack.State != ChannelUnreadable || readBack.Action != ChannelActionRetry || readBack.Command != RetryCommand {
		t.Fatalf("readBack = %+v", readBack)
	}

	if err := ClearChannelState(dataDir); err != nil {
		t.Fatalf("ClearChannelState() unexpected error: %v", err)
	}
	if st, err := ReadChannelState(dataDir); err != nil || st != nil {
		t.Fatalf("ReadChannelState(after clear) = (%+v, %v), want (nil, nil)", st, err)
	}
}

func TestWriteAndReplaceAtomicSemanticsP24(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	files := []File{
		{Path: "/etc/apt/sources.list.d/test.sources", Mode: 0o644, Content: []byte("Types: deb\n")},
		{Path: "/etc/apt/auth.conf.d/test.conf", Mode: 0o600, Content: []byte("machine example\n")},
	}
	if err := Write(root, files, -1, -1); err != nil {
		t.Fatalf("Write() unexpected error: %v", err)
	}
	for _, f := range files {
		full := filepath.Join(root, f.Path)
		got, err := os.ReadFile(full)
		if err != nil {
			t.Fatalf("ReadFile(%q): %v", full, err)
		}
		if !bytes.Equal(got, f.Content) {
			t.Fatalf("content(%q) = %q, want %q", full, got, f.Content)
		}
		info, err := os.Stat(full)
		if err != nil {
			t.Fatalf("Stat(%q): %v", full, err)
		}
		if info.Mode().Perm() != os.FileMode(f.Mode) {
			t.Fatalf("mode(%q) = %o, want %o", full, info.Mode().Perm(), f.Mode)
		}
	}

	// Replace replaces a symlink rather than writing through it.
	dir := t.TempDir()
	victim := filepath.Join(dir, "victim.txt")
	if err := os.WriteFile(victim, []byte("untouched"), 0o600); err != nil {
		t.Fatalf("WriteFile(victim): %v", err)
	}
	linkName := "target.conf"
	if err := os.Symlink(victim, filepath.Join(dir, linkName)); err != nil {
		t.Fatalf("Symlink: %v", err)
	}
	if err := Replace(dir, linkName, []byte("replaced"), 0o600, -1, -1); err != nil {
		t.Fatalf("Replace(symlink) unexpected error: %v", err)
	}
	victimData, err := os.ReadFile(victim)
	if err != nil || string(victimData) != "untouched" {
		t.Fatalf("victim was modified through symlink: (%q, %v)", victimData, err)
	}
	targetData, err := os.ReadFile(filepath.Join(dir, linkName))
	if err != nil || string(targetData) != "replaced" {
		t.Fatalf("target content = (%q, %v), want replaced", targetData, err)
	}
}

func TestCheckHandoffAndReadHandoffValidationP24(t *testing.T) {
	t.Parallel()

	inv := "0123456789abcdef0123456789abcdef"
	otherInv := "fedcba9876543210fedcba9876543210"
	cycle := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

	// checkHandoff validation branches.
	okMarshal := func() ([]byte, error) { return []byte(`{"ok":true}`), nil }
	errMarshal := func() ([]byte, error) { return nil, errors.New("boom") }

	if err := checkHandoff(errMarshal, []byte(`{"ok":true}`), cycle, &inv, cycle, inv); err == nil {
		t.Fatal("checkHandoff(marshal err) = nil, want error")
	}
	if err := checkHandoff(okMarshal, []byte(`{"ok":true} `), cycle, &inv, cycle, inv); err == nil {
		t.Fatal("checkHandoff(non-canonical bytes) = nil, want error")
	}
	if err := checkHandoff(okMarshal, []byte(`{"ok":true}`), "other", &inv, cycle, inv); err == nil {
		t.Fatal("checkHandoff(mismatched cycle) = nil, want error")
	}
	if err := checkHandoff(okMarshal, []byte(`{"ok":true}`), cycle, nil, cycle, inv); err == nil {
		t.Fatal("checkHandoff(nil invocation) = nil, want error")
	}
	if err := checkHandoff(okMarshal, []byte(`{"ok":true}`), cycle, &otherInv, cycle, inv); err == nil {
		t.Fatal("checkHandoff(mismatched invocation) = nil, want error")
	}
	if err := checkHandoff(okMarshal, []byte(`{"ok":true}`), cycle, &inv, cycle, inv); err != nil {
		t.Fatalf("checkHandoff(valid) unexpected error: %v", err)
	}

	// readHandoff rejects malformed ids and symlinked directories before reading.
	var dst map[string]any
	if _, err := readHandoff(t.TempDir(), "short", inv, os.Getuid(), 1024, &dst); err == nil {
		t.Fatal("readHandoff(bad cycle) = nil, want error")
	}
	if _, err := readHandoff(t.TempDir(), cycle, "UPPERCASE0123456789ABCDEF0123456", os.Getuid(), 1024, &dst); err == nil {
		t.Fatal("readHandoff(bad invocation) = nil, want error")
	}
	realDir := t.TempDir()
	linkDir := filepath.Join(t.TempDir(), "handoff-link")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Fatalf("Symlink: %v", err)
	}
	if _, err := readHandoff(linkDir, cycle, inv, os.Getuid(), 1024, &dst); err == nil {
		t.Fatal("readHandoff(symlink dir) = nil, want error")
	}
}
