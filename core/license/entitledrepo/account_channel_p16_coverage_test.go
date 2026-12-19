// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package entitledrepo

import (
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestServiceAccountAndProductEnvP16(t *testing.T) {
	t.Parallel()

	if _, _, err := ServiceAccount(nil); err == nil {
		t.Fatalf("ServiceAccount(nil) expected error")
	}
	if _, _, err := ServiceAccount(&user.User{Username: "root", Uid: "0", Gid: "0"}); err == nil {
		t.Fatalf("ServiceAccount(root) expected error")
	}
	if _, _, err := ServiceAccount(&user.User{Username: "bad", Uid: "abc", Gid: "100"}); err == nil {
		t.Fatalf("ServiceAccount(non-numeric uid) expected error")
	}
	if _, _, err := ServiceAccount(&user.User{Username: "neg", Uid: "100", Gid: "-1"}); err == nil {
		t.Fatalf("ServiceAccount(negative gid) expected error")
	}
	uid, gid, err := ServiceAccount(&user.User{Username: "olivares", Uid: "998", Gid: "997"})
	if err != nil || uid != 998 || gid != 997 {
		t.Fatalf("ServiceAccount valid = (%d, %d, %v), want (998, 997, nil)", uid, gid, err)
	}

	env := ProductEnv("/var/lib/olivares", "cycle-123")
	wantEnv := []string{
		"PATH=/usr/sbin:/usr/bin",
		"LC_ALL=C",
		"HOME=/var/lib/olivares",
		"INVOCATION_ID=cycle-123",
	}
	if len(env) != len(wantEnv) {
		t.Fatalf("ProductEnv len = %d, want %d", len(env), len(wantEnv))
	}
	for i := range wantEnv {
		if env[i] != wantEnv[i] {
			t.Fatalf("ProductEnv[%d] = %q, want %q", i, env[i], wantEnv[i])
		}
	}
}

func TestChannelFilesAndPathsP16(t *testing.T) {
	t.Parallel()

	ids := RepositoryIDs()
	if len(ids) != len(Suites) || ids[0] != "olivares-entitled-security" || ids[1] != "olivares-entitled-stable" {
		t.Fatalf("RepositoryIDs() = %v", ids)
	}

	// ChannelPaths for all managers plus unknown.
	if got := ChannelPaths(ManagerAPT); len(got) != 2 || got[0] != APTSources || got[1] != APTAuth {
		t.Fatalf("ChannelPaths(apt) = %v", got)
	}
	if got := ChannelPaths(ManagerDNF); len(got) != 1 || got[0] != DNFRepo {
		t.Fatalf("ChannelPaths(dnf) = %v", got)
	}
	if got := ChannelPaths(ManagerZypper); len(got) != 2 || got[0] != ZypperRepo || got[1] != ZypperCredentials {
		t.Fatalf("ChannelPaths(zypper) = %v", got)
	}
	if got := ChannelPaths("pacman"); got != nil {
		t.Fatalf("ChannelPaths(unknown) = %v, want nil", got)
	}

	// basicPart validation.
	if basicPart("") || basicPart("has space") || basicPart("has#comment") || basicPart("ctrl\x7f") || basicPart(strings.Repeat("a", 8193)) {
		t.Fatalf("expected invalid basicPart values to return false")
	}
	if !basicPart("user-1_token.ok") {
		t.Fatalf("expected valid basicPart to return true")
	}

	// Render APT, DNF, and Zypper files over HTTPS and loopback HTTP.
	for _, mgr := range []string{ManagerAPT, ManagerDNF, ManagerZypper} {
		files, err := ChannelFiles(mgr, "https://license.example.com", "acct-user", "cred-val-123")
		if err != nil {
			t.Fatalf("ChannelFiles(%s) error: %v", mgr, err)
		}
		if len(files) < 2 {
			t.Fatalf("ChannelFiles(%s) returned %d files", mgr, len(files))
		}
	}

	if _, err := ChannelFiles(ManagerAPT, "http://127.0.0.1:8443", "u", "p"); err == nil {
		t.Fatalf("ChannelFiles should reject plain http when allowLoopbackHTTP is false")
	}
	loopFiles, err := ChannelFilesForOrigin(ManagerAPT, "http://127.0.0.1:8443", "u", "p", true)
	if err != nil || len(loopFiles) != 3 {
		t.Fatalf("ChannelFilesForOrigin(loopback) = (%d files, %v)", len(loopFiles), err)
	}
	if _, err := ChannelFiles("unknown", "https://license.example.com", "u", "p"); err == nil {
		t.Fatalf("ChannelFiles(unknown manager) expected error")
	}
	if _, err := ChannelFiles(ManagerDNF, "https://license.example.com", "bad user", "p"); err == nil {
		t.Fatalf("ChannelFiles(invalid username) expected error")
	}
}

func TestChannelStateCommandsAndLifecycleP16(t *testing.T) {
	t.Parallel()

	if got := BindCommand("  "); !strings.Contains(got, DefaultDataDir) {
		t.Fatalf("BindCommand(blank) = %q, want DefaultDataDir", got)
	}
	if got := BindCommand("/srv/olivares"); !strings.Contains(got, "/srv/olivares") {
		t.Fatalf("BindCommand(custom) = %q", got)
	}

	actCases := []struct {
		in      string
		wantAct string
		wantCmd string
	}{
		{in: "", wantAct: ChannelActionRetry, wantCmd: RetryCommand},
		{in: ChannelActionRetry, wantAct: ChannelActionRetry, wantCmd: RetryCommand},
		{in: ChannelActionBind, wantAct: ChannelActionBind, wantCmd: BindCommand("/data")},
		{in: ChannelActionWayBack, wantAct: ChannelActionWayBack, wantCmd: WayBackCommand},
		{in: "unexpected", wantAct: ChannelActionInspect, wantCmd: InspectCommand},
	}
	for _, tc := range actCases {
		act, cmd, then := ChannelCommand(tc.in, "/data")
		if act != tc.wantAct || cmd != tc.wantCmd || then == "" {
			t.Fatalf("ChannelCommand(%q) = (%q, %q, %q)", tc.in, act, cmd, then)
		}
	}

	// OneLine redacts /ctx/<context>, collapses whitespace, and caps at 600 bytes + ellipsis.
	cleaned := OneLine("failed   at https://example.com/dnf/v1/ctx/secret-context-99/repodata\nnext line")
	if strings.Contains(cleaned, "secret-context-99") || !strings.Contains(cleaned, "/ctx/…") || strings.Contains(cleaned, "\n") {
		t.Fatalf("OneLine redacted = %q", cleaned)
	}
	long := OneLine(strings.Repeat("a", 700))
	if !strings.HasSuffix(long, "…") || len(long) > 605 {
		t.Fatalf("OneLine truncation len=%d suffix=%q", len(long), long[len(long)-4:])
	}

	// Full Record -> Read -> Re-record (preserves Since) -> Clear lifecycle.
	dataDir := t.TempDir()
	pubDir := filepath.Join(dataDir, channelStateDir)
	if err := os.Mkdir(pubDir, 0o755); err != nil {
		t.Fatalf("mkdir public: %v", err)
	}
	t1 := time.Date(2026, 12, 15, 8, 0, 0, 0, time.UTC)
	t2 := t1.Add(30 * time.Minute)

	// Empty dataDir read returns nil, nil.
	if st, err := ReadChannelState("  "); st != nil || err != nil {
		t.Fatalf("ReadChannelState(blank) = (%+v, %v)", st, err)
	}

	// Unknown action fails on RecordChannelState.
	if _, err := RecordChannelState(dataDir, ChannelState{State: ChannelNotRenewed, Action: "bogus"}, t1); err == nil {
		t.Fatalf("RecordChannelState(unknown action) expected error")
	}

	st1, err := RecordChannelState(dataDir, ChannelState{
		State:  ChannelNotRenewed,
		Action: ChannelActionBind,
		Reason: "403 on /ctx/abc123/repo",
	}, t1)
	if err != nil {
		t.Fatalf("RecordChannelState #1 failed: %v", err)
	}
	if !st1.Since.Equal(t1) || !st1.CheckedAt.Equal(t1) || st1.Action != ChannelActionBind {
		t.Fatalf("unexpected st1: %+v", st1)
	}

	// Second record preserves original Since.
	st2, err := RecordChannelState(dataDir, ChannelState{
		State:  ChannelUnreadable,
		Action: ChannelActionRetry,
		Reason: "timeout",
	}, t2)
	if err != nil {
		t.Fatalf("RecordChannelState #2 failed: %v", err)
	}
	if !st2.Since.Equal(t1) || !st2.CheckedAt.Equal(t2) {
		t.Fatalf("expected Since=%v CheckedAt=%v, got %+v", t1, t2, st2)
	}

	readBack, err := ReadChannelState(dataDir)
	if err != nil || readBack == nil || readBack.State != ChannelUnreadable || readBack.Command != RetryCommand {
		t.Fatalf("ReadChannelState = (%+v, %v)", readBack, err)
	}

	if err := ClearChannelState(dataDir); err != nil {
		t.Fatalf("ClearChannelState failed: %v", err)
	}
	if after, err := ReadChannelState(dataDir); after != nil || err != nil {
		t.Fatalf("ReadChannelState after clear = (%+v, %v), want (nil, nil)", after, err)
	}
	// Clearing again is a no-op.
	if err := ClearChannelState(dataDir); err != nil {
		t.Fatalf("second ClearChannelState failed: %v", err)
	}
}

func TestCheckHandoffAndValidationP16(t *testing.T) {
	t.Parallel()

	inv := "0123456789abcdef0123456789abcdef"
	cyc := "fedcba9876543210fedcba9876543210"
	canonical := []byte(`{"ok":true}`)

	if err := checkHandoff(func() ([]byte, error) { return canonical, nil }, canonical, cyc, &inv, cyc, inv); err != nil {
		t.Fatalf("checkHandoff valid failed: %v", err)
	}
	if err := checkHandoff(func() ([]byte, error) { return nil, errors.New("bad") }, canonical, cyc, &inv, cyc, inv); err == nil {
		t.Fatalf("checkHandoff marshal error should fail")
	}
	if err := checkHandoff(func() ([]byte, error) { return canonical, nil }, []byte(`{"ok":true} `), cyc, &inv, cyc, inv); err == nil {
		t.Fatalf("checkHandoff non-canonical trailing space should fail")
	}
	if err := checkHandoff(func() ([]byte, error) { return canonical, nil }, canonical, cyc, nil, cyc, inv); err == nil {
		t.Fatalf("checkHandoff nil invocation should fail")
	}
	if err := checkHandoff(func() ([]byte, error) { return canonical, nil }, canonical, "other", &inv, cyc, inv); err == nil {
		t.Fatalf("checkHandoff mismatched cycle should fail")
	}

	// ReadDNFHandoff rejects invalid cycle/invocation formats before touching the filesystem.
	if _, err := ReadDNFHandoff(t.TempDir(), "not-hex", inv, os.Getuid()); err == nil {
		t.Fatalf("ReadDNFHandoff invalid cycle should fail")
	}
	if _, err := ReadAPTHandoff(t.TempDir(), cyc, "SHORT", os.Getuid()); err == nil {
		t.Fatalf("ReadAPTHandoff invalid invocation should fail")
	}
}
