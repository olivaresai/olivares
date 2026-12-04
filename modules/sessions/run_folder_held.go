// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"

	"github.com/olivaresai/olivares/core/model"
)

// THE FOLDER A RUN WORKS IN, HELD. The engine's own acts on a session's folder (a
// turn's snapshot, the turn list, a rewind) judge the folder and then act on the directory
// that was judged, through the root they hold, never on what its name leads to afterwards.

// holdRunFolder is the folder check for the folder the run rec works in. The result holds
// that directory and carries the registered folder's policy; the caller closes it. A
// registered folder whose root no longer names it is refused here, as on every other route
// (resolveWorkspace). A run of the folder itself whose recorded path is not the folder's
// root is refused as session Git refuses it (openRunGit): only a run with a worktree, or
// with no registered folder, works in a directory of its own.
func (m *Module) holdRunFolder(ctx context.Context, tenant model.TenantID, rec model.Record) (*resolvedWorkspace, error) {
	dir := rec.String(colRunWorkspacePath)
	ws := &resolvedWorkspace{}
	if ref := rec.String(colWorkspaceRef); ref != "" {
		var err error
		if ws, err = m.resolveWorkspace(ctx, tenant, ref); err != nil {
			return nil, err
		}
		if rec.String(colRunWorktreeBranch) == "" {
			if resolvedPath(dir) != ws.rootReal {
				ws.close()
				return nil, &codedRunErr{&runErr{http.StatusConflict, "this session folder no longer matches its workspace"}, "folder_mismatch"}
			}
			return ws, nil
		}
	}
	held, err := holdRunDir(ws, dir)
	if held != ws {
		ws.close()
	}
	return held, err
}

// holdRunDir holds dir, the directory a run works in, given ws, the run's resolved folder
// (a zero value for a run without one), which stays the caller's. When dir is the registered
// folder, the result is ws itself: the root the resolution judged and holds. Any other is a
// directory the engine made for the run, named after it, directly under a root of the
// engine's own (a worktree, a session directory: joinRunDir). It is opened as that name in
// that root and kept only when it is the directory there, so a link put in its place is
// refused; it carries the registered folder's policy, and the caller closes it.
func holdRunDir(ws *resolvedWorkspace, dir string) (*resolvedWorkspace, error) {
	if ws.root != nil && dir == ws.rootReal {
		return ws, nil
	}
	// The root above is the operator's: where it leads is its own. The name in it is not.
	resolved := filepath.Join(resolvedPath(filepath.Dir(dir)), filepath.Base(dir))
	root, err := openRoot(resolved)
	switch {
	case errors.Is(err, errRootChanged):
		return nil, folderRootChanged
	case err != nil:
		return nil, mapFSErr(err)
	}
	own := *ws
	own.rootReal, own.root, own.folder, own.readOnlyHandles = resolved, root, nil, nil
	return &own, nil
}
