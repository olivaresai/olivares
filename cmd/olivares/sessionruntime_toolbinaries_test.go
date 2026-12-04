// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/internal/toolinstall"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	coreengine "github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions"
)

// stubInstaller answers detection as the installer would on a node with: a verified
// managed Claude Code release, an unverified one (its receipt no longer re-verifies), one
// on PATH, a damaged one, and for Cursor CLI a managed `agent` and an unrelated `agent` on
// PATH.
func stubInstaller(probed string, unverifiedProbed ...string) func(context.Context, toolinstall.DetectOptions) ([]toolinstall.Candidate, error) {
	return func(_ context.Context, opts toolinstall.DetectOptions) ([]toolinstall.Candidate, error) {
		var out []toolinstall.Candidate
		switch opts.Driver {
		case "claude":
			out = []toolinstall.Candidate{
				{Driver: "claude", Path: "/srv/tools/claude/2.1.300/claude", Resolved: "/srv/tools/claude/2.1.300/claude", Origin: "managed", Match: toolinstall.MatchRegistered, Executable: true},
				{Driver: "claude", Path: "/srv/tools/claude/2.1.299/claude", Resolved: "/srv/tools/claude/2.1.299/claude", Origin: "managed", Match: toolinstall.MatchUnverified, Executable: true},
				{Driver: "claude", Path: "/usr/local/bin/claude", Resolved: "/usr/local/lib/claude/claude", Origin: "path", Match: toolinstall.MatchUnregisteredObserved, Executable: true},
				{Driver: "claude", Path: "/opt/broken/claude", Resolved: "/opt/broken/claude", Origin: "default", Match: toolinstall.MatchDamaged, Executable: true},
			}
			if probed != "" {
				out = append(out, toolinstall.Candidate{Driver: "claude", Path: probed, Resolved: probed, Origin: "managed", Match: toolinstall.MatchRegistered, Executable: true,
					Probe: &toolinstall.ProbeReport{Output: "2.1.300 (Claude Code)"}})
			}
			for _, old := range unverifiedProbed {
				out = append(out, toolinstall.Candidate{Driver: "claude", Path: old, Resolved: old, Origin: "managed", Match: toolinstall.MatchUnverified, Executable: true,
					Probe: &toolinstall.ProbeReport{Output: "2.1.299 (Claude Code)"}})
			}
		case "cursor":
			out = []toolinstall.Candidate{
				{Driver: "cursor", Path: "/srv/tools/cursor/2026.10.22/agent", Resolved: "/srv/tools/cursor/2026.10.22/agent", Origin: "managed", Match: toolinstall.MatchRegistered, Executable: true},
				{Driver: "cursor", Path: "/usr/bin/agent", Resolved: "/usr/bin/agent", Origin: "path", Match: toolinstall.MatchUnregisteredObserved, Executable: true},
			}
		}
		return out, nil
	}
}

// The executables a profile may choose are exactly those the engine treats as the tool:
// verified or observed, never unverified or damaged, and for a tool whose program name is
// too generic to find by name (Cursor's `agent`), only a managed install.
func TestToolBinariesListWhatTheEngineTreatsAsTheTool(t *testing.T) {
	ctx := context.Background()
	b := toolBinaries{detect: stubInstaller(""), root: t.TempDir()}
	claude, err := b.list(ctx, "claude")
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(claude)
	if want := []string{"/srv/tools/claude/2.1.300/claude", "/usr/local/bin/claude"}; !slices.Equal(claude, want) {
		t.Fatalf("claude choices = %q, want %q", claude, want)
	}
	cursor, err := b.list(ctx, "cursor")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"/srv/tools/cursor/2026.10.22/agent"}; !slices.Equal(cursor, want) {
		t.Fatalf("cursor choices = %q, want %q", cursor, want)
	}
}

// The probe answers the exact file it ran and that file's identity; a candidate the
// engine does not treat as the tool is not probed, and a file replaced while it was being
// probed is refused.
func TestToolBinariesProbeAnswersTheFileItRan(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	exe, old := filepath.Join(dir, "claude"), filepath.Join(dir, "claude-2.1.299")
	for _, f := range []string{exe, old} {
		if err := os.WriteFile(f, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	b := toolBinaries{detect: stubInstaller(exe, old), root: t.TempDir()}
	got, err := b.probe(ctx, "claude", exe)
	if err != nil || got.Path != exe || got.Info == nil || got.Version == "" {
		t.Fatalf("probe = %+v %v, want the probed file and its identity", got, err)
	}
	if _, err := b.probe(ctx, "claude", old); err == nil || !strings.Contains(err.Error(), "treats as the tool") {
		t.Fatalf("an unverified release's probe: %v, want refused as not the tool", err)
	}

	swapping := toolBinaries{root: t.TempDir(), detect: func(ctx context.Context, opts toolinstall.DetectOptions) ([]toolinstall.Candidate, error) {
		other := exe + ".new"
		if err := os.WriteFile(other, []byte("#!/bin/sh\necho swapped\n"), 0o755); err != nil {
			return nil, err
		}
		if err := os.Rename(other, exe); err != nil {
			return nil, err
		}
		return stubInstaller(exe)(ctx, opts)
	}}
	if _, err := swapping.probe(ctx, "claude", exe); err == nil {
		t.Fatal("a file replaced during its probe was accepted")
	}
}

// Through the sessions module, as boot wires it: a superadmin who chooses an unverified
// release, or Cursor's PATH `agent`, is refused with 422 and nothing is stored.
func TestProfileBinaryPathRefusesWhatTheEngineDoesNotTreatAsTheTool(t *testing.T) {
	ctx := context.Background()
	b := toolBinaries{detect: stubInstaller(""), root: t.TempDir()}
	sm := sessions.New(sessions.WithSessionWorkspaceRoot(t.TempDir()), sessions.WithToolBinaries(b.list, b.probe))
	st, err := coreengine.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"}, sm.RegisterSchema)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var tenant model.TenantID
	if err := st.System(ctx, func(sys store.SystemScope) error {
		if _, err := sys.EnsureSystemTenant(ctx); err != nil {
			return err
		}
		org, err := sys.CreateOrg(ctx, model.Org{Name: "acme", Slug: "acme", Status: model.StatusActive})
		tenant = org.TenantID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	sm.UseData(api.NewModuleData(st))
	defer sm.Stop(context.Background())
	sm.UseExecutionEnvironmentRef("env_00000000-0000-0000-0000-000000000001")
	root := auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID(), Superadmin: true, AAL: auth.AAL3}
	prof, err := sm.CreateProfile(ctx, tenant, sessions.CreateProfileInput{Driver: "claude", ConfigHome: t.TempDir(), UserHome: t.TempDir(), DisplayName: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	unverified := "/srv/tools/claude/2.1.299/claude"
	_, err = sm.PatchProfile(ctx, tenant, prof.Ref, sessions.ProfilePatch{BinaryPath: &unverified, WorkGrantActor: root})
	if status := httpStatusOf(err); status != http.StatusUnprocessableEntity {
		t.Fatalf("an unverified release as the binary path: %v (status %d), want 422", err, status)
	}
	if got, _ := sm.GetProfile(ctx, tenant, prof.Ref); got.BinaryPath != "" {
		t.Fatalf("a refused choice was stored: %q", got.BinaryPath)
	}
}

// httpStatusOf reads the status a sessions error carries, as its route would answer it.
func httpStatusOf(err error) int {
	var status interface{ HTTPStatusCode() int }
	if errors.As(err, &status) {
		return status.HTTPStatusCode()
	}
	return 0
}
