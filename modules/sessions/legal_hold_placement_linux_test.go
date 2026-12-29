// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

// Placing a hold ends what already had a grant to write the held folder: the kernel cannot
// take a Landlock grant back from a running program, so the program is ended, and what starts
// after the placement is read-only (legal_hold_folder_files_linux_test.go).

// A terminal that was already open when the hold was placed had a read-write grant the kernel
// cannot take back from it: placing the hold ends it, its history is kept, and a terminal
// opened after that is read-only.
func TestATerminalOpenWhenAHoldIsPlacedEnds(t *testing.T) {
	gate := &folderHolds{}
	m, tenant := heldTerminalHarness(t, gate)
	folder := mkWorkspace(t, m, tenant, CreateWorkspaceParams{})
	heldFolderFiles(t, folder.RootPath)
	term := startTestTerminal(t, m, tenant, folder.WorkspaceRef)
	if err := term.send(context.Background(), "echo before-$((6*7))\r"); err != nil {
		t.Fatal(err)
	}
	readUntil(t, term, "before-42")

	gate.hold(folder.WorkspaceRef)
	if err := m.EnforceLegalHolds(context.Background(), tenant); err != nil {
		t.Fatalf("EnforceLegalHolds: %v", err)
	}
	select {
	case <-term.done():
	case <-time.After(testHangBound):
		t.Fatal("a shell with a read-write grant outlived the hold placed on its folder")
	}
	if got := term.closeReason(); got != "legal_hold" {
		t.Fatalf("close reason = %q, want legal_hold", got)
	}
	again := startTestTerminal(t, m, tenant, folder.WorkspaceRef)
	requireConfinedTerminal(t, again)
	if err := again.send(context.Background(), destroyHeldFiles); err != nil {
		t.Fatal(err)
	}
	readUntil(t, again, "tried-42")
	assertHeldFolderIntact(t, folder.RootPath)
}

// An agent process that was writing the folder when the hold was placed is stopped by the
// placement; the session stays, and its next turn starts read-only.
func TestAnAgentRunningWhenAHoldIsPlacedIsStopped(t *testing.T) {
	gate := &folderHolds{}
	session := newFakeTurnSession()
	var launched DriverLaunch
	driver := readOnlyLaunchDriver{fakeTurnDriver{session: session}, &launched}
	m, _, tenant, _ := newRuntimeHarness(t, WithRunner(&fakeRunner{}),
		WithCredentialSource(staticCred()), WithProviderDriver(driver),
		WithConfinement([]string{t.TempDir()}, false), WithHoldGate(gate))
	m.UseExecutionEnvironmentRef(testEnvRef)
	ws, err := m.createWorkspace(t.Context(), tenant, CreateWorkspaceParams{
		RootPath: t.TempDir(), Actor: "user:u1", ActorKind: model.ActorUser,
	})
	if err != nil {
		t.Fatal(err)
	}
	profile := mustCreateProfile(t, m, tenant, CreateProfileInput{
		Driver: driver.Key(), ConfigHome: t.TempDir(), UserHome: t.TempDir(),
		DisplayName: "running at placement", AuthSource: AuthSourceAccountHome,
	})
	run := startReachRun(t, m, tenant, profile, ws.WorkspaceRef, "default")
	if launched.Preset == PresetReadOnly {
		t.Fatal("a folder no hold covers launched read-only")
	}

	gate.hold(ws.WorkspaceRef)
	if err := m.EnforceLegalHolds(context.Background(), tenant); err != nil {
		t.Fatalf("EnforceLegalHolds: %v", err)
	}
	waitFor(t, "the held folder's agent session to be stopped", func() bool {
		rec, err := m.loadRun(t.Context(), tenant, run.RunRef)
		return err == nil && rec.String(colState) == stateStopped
	})
	if lr, live := m.rt.getLive(tenant, run.RunRef); live {
		lr.mu.Lock()
		asked := lr.finalized || lr.stopRequested
		lr.mu.Unlock()
		if !asked {
			t.Fatal("the held folder's agent process was not asked to stop")
		}
	}
}
