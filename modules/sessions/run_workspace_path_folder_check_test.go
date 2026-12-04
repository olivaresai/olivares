// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

// Git publication reads a past session's folder (ReadRunWorkspacePath). A session that ran
// in a registered folder is read through the resolver every use of that folder goes
// through: once the folder holds this server's data, it is not handed out.
func TestReadRunWorkspacePathAsksTheFolderCheck(t *testing.T) {
	m, _, tenant, _ := newSess(t)
	alpha, _ := launchTargetWorkspaces(t, m, tenant)
	data, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(data, "files", "x")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	ws := mkWorkspace(t, m, tenant, CreateWorkspaceParams{RootPath: folder})
	seedLaunchTargetRun(t, m, tenant, alpha, "run-in-folder", nil, func(rec model.Record) {
		rec[colRunWorkspacePath] = folder
		rec[colWorkspaceRef] = ws.WorkspaceRef
	})
	ctx := context.Background()
	if got, err := m.ReadRunWorkspacePath(ctx, tenant, alpha, "run-in-folder"); err != nil || got != folder {
		t.Fatalf("the session's folder before the engine protects its data directory = %q, %v; want %s", got, err, folder)
	}
	WithConfinement([]string{data}, false)(m) // the upgraded engine protects its data directory
	if got, err := m.ReadRunWorkspacePath(ctx, tenant, alpha, "run-in-folder"); err == nil || got != "" {
		t.Errorf("the session's folder once it holds the server's data = %q, %v; want it refused", got, err)
	}
}
