// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
)

// terminal_run.go is the browser terminal of a session that works in a folder of its own:
// «A new folder for this session», the directory this module made for the run
// (runtime_workspace_dir.go), which no registered folder holds. A terminal is otherwise a
// folder's (terminal_api.go), opened with that folder's rights; this folder has no rights to
// grant, because it is the session's, and so its launcher's alone. The routes, the shell, its
// confinement, its history and its network are a folder terminal's: the folder is the run's
// directory, the session the terminal is opened from is the run itself, and the rights a
// folder asks are replaced by one rule, asked again for as long as the shell runs: the
// person is the session's launcher, and the folder is still the session's own. A release
// that removes the folder ends its terminals.

// runTerminalPrefix starts the key of a session's own folder in the terminal table, beside
// the refs of registered folders, which never start with it.
const runTerminalPrefix = "run:"

// runTerminalKey is the terminal table's key for the folder of run runRef.
func runTerminalKey(runRef string) string { return runTerminalPrefix + runRef }

// runOfTerminalKey is the run whose folder key names, if it names one.
func runOfTerminalKey(key string) (string, bool) {
	return strings.CutPrefix(key, runTerminalPrefix)
}

type runTerminalCtxKey struct{}

// runTerminalRoutes mounts the terminal of a session's own folder under
// /v1/m/sessions/runs/{ref}/terminals: the same routes, bodies and answers as a folder's, for
// the session's launcher. A session in a registered folder answers not found here: its
// terminal is its folder's.
func (m *Module) runTerminalRoutes(reg api.RouteRegistrar, run api.EntityRef) {
	reg.HandleEntity("GET", "/runs/{ref}/terminals", permTerminal, run, m.handleListRunTerminals)
	reg.HandleEntity("POST", "/runs/{ref}/terminals", permTerminal, run, m.handleStartRunTerminal)
	reg.HandleEntity("GET", "/runs/{ref}/terminals/{tid}/stream", permTerminal, run, m.handleRunTerminalStream)
	reg.HandleEntity("POST", "/runs/{ref}/terminals/{tid}/input", permTerminal, run, m.handleRunTerminalInput)
	reg.HandleEntity("POST", "/runs/{ref}/terminals/{tid}/size", permTerminal, run, m.handleRunTerminalSize)
	reg.HandleEntity("DELETE", "/runs/{ref}/terminals/{tid}", permTerminal, run, m.handleCloseRunTerminal)
}

// onRunTerminal is r naming the session of the path as the terminal's place.
func onRunTerminal(r *http.Request) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), runTerminalCtxKey{}, chi.URLParam(r, "ref")))
}

// handleListRunTerminals lists the caller's own terminals in the session's own folder, open or ended with a server restart, oldest first, as a folder's terminals are listed. Only the session's launcher has any; a session in a registered folder is not found here.
func (m *Module) handleListRunTerminals(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	m.handleListTerminals(w, onRunTerminal(r), mc)
}

// handleStartRunTerminal opens a shell in the folder of its own that the session works in («A new folder for this session»), confined to it as the session is, with the session's network, and answers with the terminal's id. Only the session's launcher opens one, with the step-up this deployment requires; an API token is refused. A session in a registered folder is not found here: its terminal is its folder's. The optional body gives the window size in rows and columns.
func (m *Module) handleStartRunTerminal(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	m.handleStartTerminal(w, onRunTerminal(r), mc)
}

// handleRunTerminalStream serves the output of the caller's own terminal in the session's own folder as server-sent events, as a folder terminal's stream does.
func (m *Module) handleRunTerminalStream(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	m.handleTerminalStream(w, onRunTerminal(r), mc)
}

// handleRunTerminalInput types text into the caller's own terminal in the session's own folder, or answers 410 when its shell has ended; each command line is recorded in the audit ledger before the shell receives its newline.
func (m *Module) handleRunTerminalInput(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	m.handleTerminalInput(w, onRunTerminal(r), mc)
}

// handleRunTerminalSize sets the window size, in rows and columns, that the caller's own terminal in the session's own folder reports to the shell.
func (m *Module) handleRunTerminalSize(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	m.handleTerminalSize(w, onRunTerminal(r), mc)
}

// handleCloseRunTerminal ends the caller's own terminal in the session's own folder and everything it started, and records the close in the audit ledger. Releasing the session ends it too.
func (m *Module) handleCloseRunTerminal(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	m.handleCloseTerminal(w, onRunTerminal(r), mc)
}

// runTerminalOf is the run of a request on a session's own folder terminal.
func runTerminalOf(r *http.Request) (string, bool) {
	run, ok := r.Context().Value(runTerminalCtxKey{}).(string)
	return run, ok && run != ""
}

// terminalKeyOf is the terminal table's key for the place a request names: a registered
// folder's ref, or a session's own folder.
func terminalKeyOf(r *http.Request) string {
	if run, ok := runTerminalOf(r); ok {
		return runTerminalKey(run)
	}
	return chi.URLParam(r, "ref")
}

// runOwnFolder is the folder of its own that runRef works in, and the run's row id, for its
// launcher: not found for anyone else, for a run in a registered folder or a worktree, and
// for a run whose folder this module did not make or no longer holds.
func (m *Module) runOwnFolder(ctx context.Context, tenant model.TenantID, runRef string, opener model.ID) (string, model.ID, error) {
	rec, err := m.loadRun(ctx, tenant, runRef)
	if err != nil {
		return "", "", err
	}
	dir := rec.String(colRunWorkspacePath)
	if opener.IsZero() || rec.String(colRunLauncherUserID) != opener.String() ||
		rec.String(colWorkspaceRef) != "" || rec.String(colRunWorktreeBranch) != "" ||
		!rec.Bool(colRunWorkspaceDirOwned) || dir == "" {
		return "", "", notFoundErr()
	}
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return "", "", notFoundErr()
	}
	return dir, recordID(rec), nil
}

// currentRunFolderAccess asks, for the person held in mc, what a terminal of runRef's own
// folder asks at every request and while it runs: the person read again from the credential
// they signed in with (currentFolderAccess), and the folder still the session's own and the
// person its launcher.
func (m *Module) currentRunFolderAccess(ctx context.Context, mc api.ModuleContext, runRef string) (api.ModuleContext, error) {
	ref, ok := mc.Principal.Ref()
	if !ok || !m.CommunicationAuthority.bound() {
		return mc, errSFTPRefused
	}
	current, err := m.CommunicationAuthority.resolver.ResolvePrincipalScope(ctx, ref, mc.Tenant)
	if err != nil {
		return mc, err
	}
	mc.Principal = current
	if _, _, err := m.runOwnFolder(ctx, mc.Tenant, runRef, current.UserID); err != nil {
		return mc, err
	}
	return mc, nil
}

// currentTerminalAccess is the access a terminal's watch asks again, by the place it is in,
// and then the terminal right itself for the person as they are now: a person who loses
// sessions:terminal:write while the shell is open loses the shell at the next check.
func (m *Module) currentTerminalAccess(ctx context.Context, mc api.ModuleContext, key string) (api.ModuleContext, error) {
	var err error
	if run, ok := runOfTerminalKey(key); ok {
		mc, err = m.currentRunFolderAccess(ctx, mc, run)
	} else {
		mc, err = m.currentFolderAccess(ctx, mc, key)
	}
	if err != nil {
		return mc, err
	}
	return mc, terminalRight(ctx, mc)
}

// terminalRight asks whether the person in mc holds sessions:terminal:write on the place the
// terminal's route names (mc.Resource), through the same admission door as the route.
func terminalRight(ctx context.Context, mc api.ModuleContext) error {
	if !mc.Admits(ctx, permTerminal, mc.Resource) {
		return forbiddenErr("a terminal needs the terminal right, which you no longer hold")
	}
	return nil
}

// startRunFolderTerminal opens a shell in runRef's own folder for its launcher, confined to
// that folder as a session in a folder is, with the session's network.
func (m *Module) startRunFolderTerminal(ctx context.Context, tenant model.TenantID, runRef string, opener model.ID, who terminalWho, rows, cols uint16, tools ...string) (*terminal, error) {
	dir, id, err := m.runOwnFolder(ctx, tenant, runRef, opener)
	if err != nil {
		return nil, err
	}
	rec, err := m.loadRun(ctx, tenant, runRef)
	if err != nil {
		return nil, err
	}
	// A legal hold on the session, its person, its agent or the organization covers its own
	// folder: the shell is read-only there, as in a registered folder under a hold.
	held, err := m.runFolderHeld(ctx, tenant, rec, runRef)
	if err != nil {
		return nil, err
	}
	if err := m.refuseHeldRemote(ctx, tenant, rec.String(colRunOn), held); err != nil {
		return nil, err
	}
	ws, err := m.runFolderWorkspace(dir, id, runRef)
	if err != nil {
		return nil, err
	}
	if held {
		ws.underHold, ws.mountMode = true, mountRO
	}
	if err := m.judgeGit(ctx, tenant, ws); err != nil {
		ws.close()
		return nil, err
	}
	return m.startTerminalIn(ctx, tenant, ws, runTerminalKey(runRef), runRef, opener, who, rows, cols, tools...)
}

// runFolderWorkspace is a session's own folder as a folder a child is started in: judged
// once, held by its handle, with this node's protected paths.
func (m *Module) runFolderWorkspace(dir string, id model.ID, runRef string) (*resolvedWorkspace, error) {
	dirReal, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, notFoundErr()
	}
	root, err := os.OpenRoot(dirReal)
	if err != nil {
		return nil, notFoundErr()
	}
	ws := &resolvedWorkspace{id: id, rootReal: dirReal, mountMode: mountRW, root: root, protect: m.rt.confineProtect, ownRun: runRef}
	if err := ws.holdFolder(); err != nil {
		ws.close()
		return nil, folderRootChanged
	}
	return ws, nil
}
