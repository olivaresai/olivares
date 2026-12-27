// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"path/filepath"
	"slices"
	"strings"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/sdk/gitlayout"
)

// legal_hold_linked_git.go keeps a repository under a legal hold from what runs in its linked
// worktrees. A folder made with `git worktree add` has its index and HEAD in its repository's Git
// directory, and shares the objects, refs and logs of that directory. Both directories lie outside
// the folder, and a program in the folder is granted them (grantedGitDirs), so a hold that covers
// them binds that program as it binds one in the held folder:
//   - what starts in the worktree has them read-only and bound read-only (LaunchSpec.HeldFolders),
//     and the console's Git changes nothing through them (sessionGit.writeRefusal);
//   - what runs there is recorded with them, so a hold placed later refuses its registration or
//     ends it (refuseHeldGit, enforceLegalHolds).
//
// The worktree's own files are not the held folder's: they stay writable.
//
// Where both directories are is written in the worktree's .git file, which what runs there can
// change. So it is read once, when the folder is judged (judgeGit) or its launch is built
// (gitLayout), and that reading is what the launch grants, keeps read-only and records.

// gitLayout is the Git layout of dir for a launch in it: in the folder ws holds, the one read when
// the folder was judged; elsewhere, the one dir's .git names now. ok is false for a folder that is
// no Git folder.
func (ws *resolvedWorkspace) gitLayout(dir string) (layout gitlayout.Layout, ok bool) {
	switch {
	case ws == nil || ws.rootReal == "" || dir != ws.rootReal:
		return gitlayout.Read(dir)
	case ws.git == nil:
		return gitlayout.ReadReal(dir)
	}
	return *ws.git, ws.git.GitDir != ""
}

// judgeGit reads the Git layout of the folder ws holds and asks the legal holds about the Git
// directories it has outside the folder. Holds that cannot be read refuse the folder's use (503
// legal_hold_unavailable), as they do for the folder itself.
func (m *Module) judgeGit(ctx context.Context, tenant model.TenantID, ws *resolvedWorkspace) error {
	layout, _ := gitlayout.ReadReal(ws.rootReal)
	held, err := m.heldAmong(ctx, tenant, grantedGitDirs(ws.rootReal, layout, nil))
	if err != nil {
		return err
	}
	ws.git, ws.gitUnderHold = &layout, held
	return nil
}

// heldGitDirs are the Git directories under a legal hold that a program in ws is granted. One this
// server grants to no program there (grantedGitDirs) is not among them, and has nothing to bind.
func (ws *resolvedWorkspace) heldGitDirs() []string {
	if ws == nil || ws.git == nil || len(ws.gitUnderHold) == 0 {
		return nil
	}
	return slices.DeleteFunc(grantedGitDirs(ws.rootReal, *ws.git, ws.protect), func(dir string) bool {
		return !slices.Contains(ws.gitUnderHold, dir)
	})
}

// gitDirsOutside are the Git directories a program in dir, whose layout is layout, is granted
// outside dir and outside the registered folder ws holds: the hold on that folder covers the ones
// in it.
func (m *Module) gitDirsOutside(ws *resolvedWorkspace, dir string, layout gitlayout.Layout) []string {
	return slices.DeleteFunc(grantedGitDirs(dir, layout, m.rt.confineProtect), func(path string) bool {
		return ws != nil && ws.rootReal != "" && pathWithin(path, ws.rootReal)
	})
}

// gitDirsOfFolder is gitDirsOutside for a program that works in the folder ws holds itself.
func (m *Module) gitDirsOfFolder(ws *resolvedWorkspace) []string {
	layout, _ := ws.gitLayout(ws.rootReal)
	return m.gitDirsOutside(ws, ws.rootReal, layout)
}

// holdGitOutside keeps the held ones of spec's Git directories read-only to the session, where the
// resolution of its folder has not judged them already (judgeGit): in a folder of the session's
// own and in its own worktree.
func (m *Module) holdGitOutside(ctx context.Context, tenant model.TenantID, ws *resolvedWorkspace, node string, spec *LaunchSpec) error {
	if ws != nil && spec.Dir == ws.rootReal {
		return nil
	}
	held, err := m.heldAmong(ctx, tenant, spec.gitDirs)
	if err != nil || len(held) == 0 {
		return err
	}
	if err := m.refuseHeldRemote(ctx, tenant, node, true); err != nil {
		return err
	}
	for _, dir := range held {
		spec.HeldFolders = appendUniquePath(spec.HeldFolders, dir)
	}
	spec.ConfinementRequireTruncateProtection = true
	return nil
}

// heldAmong returns the Git directories of dirs that a legal hold covers.
func (m *Module) heldAmong(ctx context.Context, tenant model.TenantID, dirs []string) ([]string, error) {
	var held []string
	for _, dir := range dirs {
		is, err := m.gitDirHeld(ctx, tenant, dir)
		if err != nil {
			return nil, err
		}
		if is {
			held = append(held, dir)
		}
	}
	return held, nil
}

// refuseHeldGit refuses a program once a legal hold covers one of dirs, the Git directories it is
// granted outside its folder, that its start did not bind read-only (bound). again is what the
// person can do.
func (m *Module) refuseHeldGit(ctx context.Context, tenant model.TenantID, dirs, bound []string, again string) error {
	held, err := m.heldAmong(ctx, tenant, slices.DeleteFunc(slices.Clone(dirs), func(dir string) bool { return pathCoveredBy(dir, bound) }))
	if err == nil && len(held) > 0 {
		err = heldGitErr(again)
	}
	return err
}

func heldGitErr(what string) error {
	return &codedRunErr{&runErr{http.StatusLocked, "this folder's Git repository is under a legal hold; " + what}, "legal_hold"}
}

// gitDirHeld reports whether a legal hold covers dir, a Git directory outside the folder it was
// found from: a registered folder it touches is held, or it lies in the own folder of a session
// under a hold.
func (m *Module) gitDirHeld(ctx context.Context, tenant model.TenantID, dir string) (bool, error) {
	if m.holdGate == nil {
		return false, nil
	}
	held, err := m.PathUnderLegalHold(ctx, tenant, dir)
	if run := m.ownFolderRun(dir); err == nil && !held && run != "" {
		held, err = m.ownRunHeld(api.EngineAuthority(ctx), tenant, run)
	}
	return held, err
}

// ownFolderRun is the session whose own folder dir lies in, "" for none: the folder is named by
// its session (joinRunDir).
func (m *Module) ownFolderRun(dir string) string {
	if m.rt.sessionWorkspaceRoot == "" {
		return ""
	}
	rel, err := filepath.Rel(resolvedPath(m.rt.sessionWorkspaceRoot), dir)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return ""
	}
	run, _, _ := strings.Cut(rel, string(filepath.Separator))
	return run
}

// ownRunHeld reports whether a legal hold covers the own folder of the session runRef by the
// session, its person, its agent or the organization (ownFolderHeld). Once its record is gone, the
// hold on the session itself and the organization's are what is left to ask.
func (m *Module) ownRunHeld(ctx context.Context, tenant model.TenantID, runRef string) (bool, error) {
	subjects := [][2]string{{holdSubjectSession, runRef}}
	rec, err := m.loadRun(ctx, tenant, runRef)
	switch {
	case err == nil:
		subjects = runHoldSubjects(rec, runRef, false)
	case !runMissing(err): // the holds on its person and its agent cannot be told
		m.warnf("sessions: could not read a session for the legal holds on its folder; refusing (fail closed)", "run_ref", runRef, "err", redactErr(err))
		return false, folderHoldUnreadErr()
	}
	return m.ownFolderHeld(ctx, tenant, subjects)
}
