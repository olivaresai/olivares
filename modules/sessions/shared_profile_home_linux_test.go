// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// The terminal Pedro opens from his own session on the organization's shared profile (a real
// shell under its real confinement) cannot read or list the tool state of Ivan's session on that
// profile, nor the profile's shared home.
func TestSharedProfileSessionTerminalCannotReadAnotherPersonsToolState(t *testing.T) {
	f := newSharedProfileFixture(t, providerDriverOpenCode)
	ivan, pedro := model.NewID(), model.NewID()
	ivanHome := f.launch(t, ivan.String()).ProviderHome
	db := filepath.Join(ivanHome.UserHome, ".local", "share", "opencode", "opencode.db")
	if err := os.MkdirAll(filepath.Dir(db), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(db, []byte("ivan-transcript"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.launch(t, pedro.String())
	folder := mkWorkspace(t, f.m, f.tenant, CreateWorkspaceParams{})
	liveSessionIn(t, f.m, f.st, f.tenant, folder, "run-pedro", pedro, nil)
	term, err := f.m.startSessionTerminal(context.Background(), f.tenant, folder.WorkspaceRef, "run-pedro", pedro,
		terminalWho{Actor: "user:" + pedro.String(), Kind: model.ActorUser}, 24, 80)
	if err != nil {
		t.Fatalf("Pedro's session terminal: %v", err)
	}
	t.Cleanup(func() { term.close("test") })
	if term.confinement.Mode == confine.ModeNone {
		confine.RequireConfined(t, fmt.Errorf("the terminal started with no confinement: %s", term.confinement.Reason))
	}
	if read := shellSays(t, term, "readivan", `$(cat `+db+` 2>/dev/null; echo :$?)`); read != ":1" {
		t.Fatalf("Pedro's session terminal read Ivan's tool state: %q, want a refusal (:1)", read)
	}
	for _, dir := range []string{ivanHome.UserHome, f.profile.UserHome} {
		if listed := shellSays(t, term, "listivan", `$(ls `+dir+` >/dev/null 2>&1; echo $?)`); listed == "0" {
			t.Fatalf("Pedro's session terminal listed %s", dir)
		}
	}
}
