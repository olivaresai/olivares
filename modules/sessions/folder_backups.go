// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/model"
)

// folder_backups.go gets a folder's files back from a backup: into a new subfolder of the
// folder itself, restored-<day>/, never on top of what is there, and with no other folder and
// no database touched. A superadministrator, the folder's owner and, for a shared folder of no
// department, an administrator of the organization do it in every edition; the edition's hook
// (departmentFolderBackups) adds who else does.

// FolderBackups is the server's backups as this module needs them (core/api Server).
type FolderBackups interface {
	FolderBackups(ctx context.Context, ref string) ([]api.FolderBackup, error)
	RestoreFolderBackup(ctx context.Context, req api.FolderRestore) (dr.FolderCopyReport, error)
}

// UseFolderBackups binds the server's backups before the module serves. Without it the two
// routes answer 501.
func (m *Module) UseFolderBackups(b FolderBackups) { m.folderBackups = b }

// folderBackupRights are what a person may do with the backups of one folder.
type folderBackupRights struct {
	list, restore bool
}

type folderBackupDTO struct {
	// Backup is the backup's reference: name it to restore from it.
	Backup    string `json:"backup"`
	CreatedAt string `json:"created_at"`
	// Files and SizeBytes are what the backup holds of this folder.
	Files     int   `json:"files"`
	SizeBytes int64 `json:"size_bytes"`
}

type folderBackupListDTO struct {
	Items api.JSONArray[folderBackupDTO] `json:"items"`
	// CanRestore says whether the caller may restore the folder; an audit role only lists.
	CanRestore bool `json:"can_restore"`
}

type folderRestoreRequest struct {
	Backup string `json:"backup"`
	// To names the new subfolder; empty is restored-<YYYYMMDD>.
	To string `json:"to"`
	// Passphrase opens a backup made with one of its own; empty is the server's.
	Passphrase string `json:"passphrase"`
}

type folderRestoreLinkDTO struct {
	Path   string `json:"path"`
	Target string `json:"target"`
}

type folderRestoreDTO struct {
	WorkspaceRef string `json:"workspace_ref"`
	Backup       string `json:"backup"`
	// Path is the new subfolder, relative to the folder.
	Path      string `json:"path"`
	Files     int    `json:"files"`
	SizeBytes int64  `json:"size_bytes"`
	// LinksLeftOut counts the symbolic links the backup holds, which are never restored;
	// Links names the first of them, and none of another person's own folder.
	LinksLeftOut int                    `json:"links_left_out"`
	Links        []folderRestoreLinkDTO `json:"links"`
	// EntriesLeftOut counts what lies outside the subfolders the folder exposes.
	EntriesLeftOut int `json:"entries_left_out"`
}

// folderBackupRoutes mounts the two routes on the folder door reg (folderRoutes).
func (m *Module) folderBackupRoutes(reg api.RouteRegistrar, folder api.EntityRef) {
	folder.ConcealDeniedAsNotFound = true
	folder.DeniedRoleDisclosed = true
	folder.DeniedReadPermission = permWsRead
	folder.RefusalDisclosedTo = m.administersOnlyADepartment
	list, restore := folder, folder
	list.HiddenFrom = m.folderBackupsHiddenFrom(permWsRead, m.listsBackupsAsAuditor)
	list.AlsoAdmits = func(ctx context.Context, caller auth.Principal, tenant model.TenantID, row model.Record) (auth.Permission, auth.ResourceAttrs, bool) {
		perm, on, offered, shared := m.folderBackupsAuditOf(ctx, caller, tenant, row)
		return perm, on, offered && shared
	}
	restore.HiddenFrom = m.folderBackupsHiddenFrom(permWsWrite, nil)
	reg.HandleEntity("GET", "/workspaces/{ref}/backups", permWsRead, list, m.handleListFolderBackups)
	reg.HandleEntity("POST", "/workspaces/{ref}/restore", permWsWrite, restore, m.handleRestoreFolder)
}

// folderBackupsHiddenFrom is the folder door's rule (folderHiddenFrom) with two exceptions. A
// superadministrator restores another person's «My files», which the door hides from everyone
// but its owner: they see no file in it, and the copy lands in the person's own folder. And
// also, when set, shows a folder to who may not read it (listsBackupsAsAuditor).
// isDeploymentSuperadmin reports whether caller is a live deployment superadministrator,
// not a narrowed AI agent session or tenant-scoped principal.
func isDeploymentSuperadmin(caller auth.Principal) bool {
	return caller.Superadmin && caller.SessionScope().IsZero() && caller.SessionIdentity == ""
}

func (m *Module) folderBackupsHiddenFrom(perm auth.Permission, also func(context.Context, auth.Principal, model.TenantID, model.Record) bool) func(context.Context, auth.Principal, model.TenantID, auth.ResourceAttrs, model.Record) (bool, error) {
	hidden := m.folderHiddenFrom(false, perm)
	return func(ctx context.Context, caller auth.Principal, tenant model.TenantID, res auth.ResourceAttrs, row model.Record) (bool, error) {
		if isDeploymentSuperadmin(caller) || also != nil && also(ctx, caller, tenant, row) {
			return false, nil
		}
		return hidden(ctx, caller, tenant, res, row)
	}
}

// folderBackupsAuditOf is the question whose yes lets the caller list the backups of the folder
// row without reading the folder (folderBackupsAudit, the edition's), whether the edition asks
// it, and whether row is a shared folder: a person's own is nobody else's. It reads the store
// for an absent folder too.
func (m *Module) folderBackupsAuditOf(ctx context.Context, caller auth.Principal, tenant model.TenantID, row model.Record) (perm auth.Permission, on auth.ResourceAttrs, offered, shared bool) {
	if m.Data == nil {
		return "", on, false, false
	}
	id := model.NewID() // an id nobody holds
	if row != nil {
		id = model.ID(row.String(model.ColID))
	}
	owner, department, err := m.folderOwner(ctx, tenant, id)
	perm, on, offered = m.folderBackupsAudit(caller, tenant, department)
	return perm, on, offered, err == nil && row != nil && !strings.HasPrefix(owner, personalOwnerPrefix)
}

// listsBackupsAsAuditor reports whether the caller may list the backups of the folder row by
// that question. It asks it of every reference, so that a hidden folder and an absent one take
// the same time.
func (m *Module) listsBackupsAsAuditor(ctx context.Context, caller auth.Principal, tenant model.TenantID, row model.Record) bool {
	perm, on, offered, shared := m.folderBackupsAuditOf(ctx, caller, tenant, row)
	if !offered || m.WorkAuthorizer == nil {
		return false
	}
	allowed := m.WorkAuthorizer.Authorize(auth.WithAuthorizationRecording(ctx, nil), auth.Request{
		Principal: caller, Tenant: tenant, Permission: perm, Resource: on,
	}).Allow
	return allowed && shared
}

// folderBackupRightsOf decides what the caller may do with the backups of the folder rec.
func (m *Module) folderBackupRightsOf(ctx context.Context, mc api.ModuleContext, rec model.Record) (folderBackupRights, error) {
	all := folderBackupRights{list: true, restore: true}
	if isDeploymentSuperadmin(mc.Principal) {
		return all, nil
	}
	owner, department, err := m.folderOwner(ctx, mc.Tenant, model.ID(rec.String(model.ColID)))
	if err != nil {
		return folderBackupRights{}, errors.Join(&runErr{http.StatusServiceUnavailable, "folder resource is unavailable"}, err)
	}
	if strings.HasPrefix(owner, personalOwnerPrefix) {
		if personalFolderOwner(mc.Principal) == owner {
			return all, nil
		}
		return folderBackupRights{}, nil // a person's folder is that person's
	}
	if _, confined := mc.Principal.ConfinedWorkspaceIn(mc.Tenant); department.IsZero() && !confined &&
		mc.Admits(ctx, permWsAdmin, auth.ResourceFor(permWsAdmin)) {
		return all, nil // the organization's folder, by an administrator of the organization
	}
	return m.departmentFolderBackups(ctx, mc, department)
}

// admitFolderBackups is the start of both handlers: the folder's row and the caller's rights
// on its backups. It has answered the request when ok is false.
func (m *Module) admitFolderBackups(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) (rights folderBackupRights, ok bool) {
	if m.Data == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorBody("workspace registry not available"))
		return rights, false
	}
	rec, err := m.loadWorkspaceRec(r.Context(), mc.Tenant, chi.URLParam(r, "ref"))
	if err == nil {
		rights, err = m.folderBackupRightsOf(r.Context(), mc, rec)
	}
	if err != nil {
		writeRunErr(w, r, err)
		return rights, false
	}
	return rights, true
}

var errFolderBackupsUnavailable = &runErr{http.StatusNotImplemented, "this server keeps no backups to restore a folder from"}

// handleListFolderBackups lists the backups that hold a folder, newest first, with the count and size of what each holds of it and never a file's name; only who may restore the folder, and an audit role in Olivares AI Business, reads it.
func (m *Module) handleListFolderBackups(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	rights, ok := m.admitFolderBackups(w, r, mc)
	if !ok {
		return
	}
	if !rights.list {
		writeRunErr(w, r, forbiddenErr(folderBackupsRefusal))
		return
	}
	if m.folderBackups == nil {
		writeRunErr(w, r, errFolderBackupsUnavailable)
		return
	}
	backups, err := m.folderBackups.FolderBackups(r.Context(), chi.URLParam(r, "ref"))
	if err != nil {
		writeRunErr(w, r, folderBackupErr(err))
		return
	}
	out := folderBackupListDTO{CanRestore: rights.restore}
	for _, b := range backups {
		out.Items = append(out.Items, folderBackupDTO{Backup: b.ID, CreatedAt: b.CreatedAt, Files: b.Files, SizeBytes: b.SizeBytes})
	}
	writeJSON(w, http.StatusOK, out)
}

// handleRestoreFolder puts what a backup holds of a folder into a new subfolder of it, restored-YYYYMMDD unless the request names another, and changes nothing that is there; symbolic links are left out and named, and the restore is recorded in the audit ledger before a file is written.
func (m *Module) handleRestoreFolder(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	rights, ok := m.admitFolderBackups(w, r, mc)
	if !ok {
		return
	}
	if !rights.restore {
		writeRunErr(w, r, forbiddenErr(folderBackupsRefusal))
		return
	}
	if err := refuseSessionFolderChange(mc); err != nil {
		writeRunErr(w, r, err)
		return
	}
	var req folderRestoreRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if req.Backup == "" {
		writeRunErr(w, r, badRequest("backup must name one of the folder's backups"))
		return
	}
	out, err := m.restoreFolder(r.Context(), mc.Tenant, chi.URLParam(r, "ref"), req, mc.Principal)
	if err != nil {
		writeRunErr(w, r, folderBackupErr(err))
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

const folderRestoreGitRefusal = "a restore does not go into a Git directory (.git, or a bare repository): name another subfolder"

// restoreFolder makes the copy through the folder's jail: the held root, its allowed
// subpaths, its mount mode and the Git guard. The ledger entry precedes the first write
// (deny-closed), and a copy that then fails leaves nothing and a second entry that says so.
func (m *Module) restoreFolder(ctx context.Context, tenant model.TenantID, ref string, req folderRestoreRequest, caller auth.Principal) (folderRestoreDTO, error) {
	if m.folderBackups == nil {
		return folderRestoreDTO{}, errFolderBackupsUnavailable
	}
	ws, err := m.resolveWorkspace(ctx, tenant, ref)
	if err != nil {
		return folderRestoreDTO{}, err
	}
	defer ws.close()
	if ws.mountMode == mountRO {
		return folderRestoreDTO{}, forbiddenErr("workspace is read-only")
	}
	restore := api.FolderRestore{
		Backup: req.Backup, Passphrase: req.Passphrase, Ref: ref, Folder: ws.root, Path: ws.rootReal, To: req.To,
	}
	if req.To != "" {
		abs, err := ws.jail(req.To, false)
		if err != nil {
			return folderRestoreDTO{}, mapFSErr(err)
		}
		// In every folder, a person's own included (refuseGitPath spares it): the backup's
		// files, put among Git's own, would be hooks and configuration Git runs.
		if refuseGitAt(ws.rootReal, req.To, realTarget(abs)) != nil {
			return folderRestoreDTO{}, badRequest(folderRestoreGitRefusal)
		}
	}
	if len(ws.allowSubpaths) > 0 {
		// The folder exposes some subfolders only: the copy lies in one, and holds nothing
		// the folder does not expose.
		restore.Parent = normRel(ws.allowSubpaths[0])
		restore.Admit = func(name string) bool {
			return underAllowedSubpath(ws.rootReal, ws.allowSubpaths, filepath.Join(ws.rootReal, filepath.FromSlash(name)))
		}
	}
	entry := wsMutationInput{workspaceID: ws.id, workspaceRef: ref, folder: ws.rootReal, op: "folder-restore", actor: caller.Actor(), actorKind: caller.ActorKind()}
	recorded := false
	restore.Record = func(dest string, tree dr.Tree, createdAt string) error {
		entry.path, entry.contentHash, entry.paths = dest, tree.SHA256, []string{dest}
		entry.meta = map[string]any{"backup": req.Backup, "backup_created_at": createdAt, "folder": ws.rootReal}
		if err := m.sealWorkspaceMutation(ctx, tenant, entry); err != nil {
			return refusalWithCause(&runErr{http.StatusServiceUnavailable, "could not record the restore (denied)"}, err)
		}
		recorded = true
		return nil
	}
	rep, err := m.folderBackups.RestoreFolderBackup(ctx, restore)
	if err != nil {
		if recorded {
			entry.op, entry.folder = "folder-restore-failed", ""
			if serr := m.sealWorkspaceMutation(context.WithoutCancel(ctx), tenant, entry); serr != nil {
				m.warnf("sessions: a folder restore failed and that could not be recorded", "err", redactErr(serr))
			}
		}
		return folderRestoreDTO{}, err
	}
	out := folderRestoreDTO{WorkspaceRef: ref, Backup: req.Backup, Path: rep.Dest, Files: rep.Files, SizeBytes: rep.Bytes,
		LinksLeftOut: rep.LinksLeftOut, Links: []folderRestoreLinkDTO{}, EntriesLeftOut: rep.EntriesLeftOut}
	if strings.HasPrefix(ws.owner, personalOwnerPrefix) && ws.owner != personalFolderOwner(caller) {
		return out, nil // where the links of a person's own folder lead is theirs to know
	}
	for _, l := range rep.Links {
		out.Links = append(out.Links, folderRestoreLinkDTO{Path: l.Path, Target: l.Target})
	}
	return out, nil
}

// folderBackupErr is err as the routes answer it.
func folderBackupErr(err error) error {
	var room *dr.NoRoomError
	var scratch *dr.NoScratchError
	switch {
	case errors.As(err, new(*runErr)):
		return err // already an answer
	case errors.Is(err, api.ErrFolderBackupsUnavailable):
		return errFolderBackupsUnavailable
	case errors.Is(err, api.ErrFolderBackupNotFound):
		return &runErr{http.StatusNotFound, api.ErrFolderBackupNotFound.Error()}
	case errors.Is(err, api.ErrFolderBackupKey):
		return &runErr{http.StatusUnprocessableEntity, api.ErrFolderBackupKey.Error()}
	case errors.Is(err, api.ErrFolderBackupBusy):
		return &runErr{http.StatusConflict, api.ErrFolderBackupBusy.Error()}
	case errors.Is(err, dr.ErrFolderCopyExists):
		return &runErr{http.StatusConflict, dr.ErrFolderCopyExists.Error()}
	case errors.Is(err, dr.ErrFolderCopyDestination):
		return badRequest(dr.ErrFolderCopyDestination.Error())
	case errors.As(err, &room), errors.As(err, &scratch):
		return refusalWithCause(&runErr{http.StatusInsufficientStorage, "nothing was restored: this server has no room for the copy, or to unpack the backup"}, err)
	default:
		return refusalWithCause(&runErr{http.StatusInternalServerError, "nothing was restored: the server could not read the backup or write the copy"}, err)
	}
}
