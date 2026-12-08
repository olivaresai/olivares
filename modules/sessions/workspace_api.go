// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Permission tiers for the WORKSPACE / governed file surface. Read covers the
// folder and its listing (list, stat, a search by name: names, sizes, owner, state);
// content read covers what the files hold (a file's bytes, the zip, a search of the
// text, SFTP, a run's folder diff); write covers write/mkdir/move/delete (the file edits
// a session makes); admin covers register/configure/deregister (granting/revoking
// filesystem reach). Content read was split from read: every
// role that reads a folder still reads its files (viewer and up by the read tier, member
// by name), a role, group or policy stored before the split keeps it through read
// (modules/governance/session_permission_upgrade.go), and a role written after it may
// list folders without reading them.
const (
	permWsRead    auth.Permission = "sessions:workspace:read"
	permWsContent auth.Permission = "sessions:workspace-content:read"
	permWsWrite   auth.Permission = "sessions:workspace:write"
	permWsAdmin   auth.Permission = "sessions:workspace:admin"
	// permTerminal opens a shell or an SFTP connection in a folder; the folder
	// rights a terminal needs are still asked under permWsWrite.
	permTerminal auth.Permission = "sessions:terminal:write"
)

// maxUploadBytes is the hard ceiling for a single write body before the per-workspace
// size limit applies (defense against a runaway upload).
const maxUploadBytes = 64 << 20

// workspacePermissions are the workspace-plane permissions, appended to the module set.
func workspacePermissions() []auth.Permission {
	return []auth.Permission{permWsRead, permWsContent, permWsWrite, permWsAdmin, permTerminal}
}

// errWorkspaceNotFound is the single 404 answer across the folder route family,
// matching core/api's response for store.ErrNotFound byte for byte so a concealed
// folder cannot be distinguished from a nonexistent ref.
var errWorkspaceNotFound = &codedRunErr{
	runErr: &runErr{status: http.StatusNotFound, msg: store.ErrNotFound.Error()},
	code:   "not_found",
}

// workspaceRoutes mounts the workspace registry + governed file endpoints under
// /v1/m/sessions/. The relative file path travels as ?path=<rel> (never a URL
// segment) so the jail is unambiguous and a slash cannot break routing.
func (m *Module) workspaceRoutes(reg api.RouteRegistrar) {
	folder := api.EntityRef{Kind: workspaceKind, IDParam: "ref", LookupColumn: colWsRef, ResourceKind: "resource"}
	concealedFolder := folder
	concealedFolder.ConcealDeniedAsNotFound = true
	// Setup commands and project configuration: a person's own folder is managed by its
	// owner under the folder's read/write tier, while a shared folder requires folder
	// administration (workspaceSetupOrConfigAllowed).
	reg.HandleEntity("PUT", "/workspaces/{ref}/setup-command", permWsWrite, concealedFolder, m.handleSetWorkspaceSetup)
	reg.HandleEntity("POST", "/workspaces/{ref}/setup-command/approve", permWsWrite, concealedFolder, m.handleApproveWorkspaceSetup)
	reg.HandleEntity("POST", "/workspaces/{ref}/wiki", permWsAdmin, concealedFolder, m.handleInitWikiRoute)
	// A folder's remote: read by whoever reads the folder; set by its registrar (the
	// person of a personal folder, else an administrator of folders), which the handler
	// decides, so the route asks only the folder read tier (workspace_remote.go).
	reg.HandleEntity("GET", "/workspaces/{ref}/remote", permWsRead, folder, m.handleGetWorkspaceRemote)
	reg.HandleEntity("PUT", "/workspaces/{ref}/remote", permWsRead, concealedFolder, m.handleSetWorkspaceRemote)
	reg.HandleEntity("DELETE", "/workspaces/{ref}/remote", permWsRead, concealedFolder, m.handleDeleteWorkspaceRemote)
	// A department's administrator registers a folder in it: the collection scope
	// admits a scoped grant at the department the body names. A registrar without
	// the capability keeps the tenant-wide admission, which grants less.
	create := reg
	if scoped, capable := reg.(api.CollectionScopeRouteRegistrar); capable {
		create = scoped.WithCollectionScope(api.CollectionScopeRef{WorkspaceBodyField: "workspace_id", WorkspaceQueryParam: "workspace_id"})
	}
	create.Handle("POST", "/workspaces", permWsAdmin, m.handleCreateWorkspace)
	reg.Handle("GET", "/workspaces", permWsRead, m.handleListWorkspaces)
	reg.Handle("GET", "/workspace-candidates", permWsAdmin, m.handleWorkspaceCandidates)
	reg.Handle("GET", "/personal-folders-settings", permWsRead, m.handlePersonalFoldersSettings)
	reg.Handle("PUT", "/personal-folders-settings", permWsAdmin, m.handlePersonalFoldersSettings)
	reg.HandleEntity("GET", "/workspaces/{ref}", permWsRead, folder, m.workspaceRight(permWsRead, auth.TrusteeRead, m.handleGetWorkspace))
	reg.HandleEntity("PATCH", "/workspaces/{ref}", permWsAdmin, folder, m.handlePatchWorkspace)
	reg.HandleEntity("DELETE", "/workspaces/{ref}", permWsAdmin, folder, m.handleDeleteWorkspace)
	reg.HandleEntity("GET", "/workspaces/{ref}/files", permWsRead, folder, m.workspaceRight(permWsRead, auth.TrusteeRead, m.handleListFiles))
	reg.HandleEntity("GET", "/workspaces/{ref}/files/stat", permWsRead, folder, m.workspaceRight(permWsRead, auth.TrusteeRead, m.handleStatFile))
	reg.HandleEntity("GET", "/workspaces/{ref}/files/search", permWsRead, folder, m.workspaceRight(permWsRead, auth.TrusteeRead, m.handleSearchFiles))
	reg.HandleEntity("GET", "/workspaces/{ref}/files/raw", permWsContent, folder, m.workspaceRight(permWsContent, auth.TrusteeRead, m.handleReadFile))
	reg.HandleEntity("GET", "/workspaces/{ref}/files/archive", permWsContent, folder, m.workspaceRight(permWsContent, auth.TrusteeRead, m.handleArchiveFiles))
	reg.HandleEntity("PUT", "/workspaces/{ref}/files/raw", permWsWrite, folder, m.workspaceRight(permWsWrite, auth.TrusteeWrite, m.handleWriteFile))
	reg.HandleEntity("POST", "/workspaces/{ref}/files/dir", permWsWrite, folder, m.workspaceRight(permWsWrite, auth.TrusteeCreate, m.handleMkdir))
	reg.HandleEntity("POST", "/workspaces/{ref}/files/move", permWsWrite, folder, m.workspaceRight(permWsWrite, auth.TrusteeErase, m.handleMoveFile))
	reg.HandleEntity("DELETE", "/workspaces/{ref}/files", permWsWrite, folder, m.workspaceRight(permWsWrite, auth.TrusteeErase, m.handleDeleteFile))
	reg.HandleEntity("GET", "/workspaces/{ref}/project-config", permWsRead, concealedFolder, m.handleGetProjectConfig)
	reg.HandleEntity("POST", "/workspaces/{ref}/project-config/approve", permWsWrite, concealedFolder, m.handleApproveProjectConfig)
	m.terminalRoutes(reg, folder)
	m.sftpRoutes(reg, folder)
}

// workspaceRight checks the canonical trustee action at the folder Resource.
// The published module permission still bounds the caller's credential.
func (m *Module) workspaceRight(permission auth.Permission, right auth.TrusteeRight, next api.ModuleHandler) api.ModuleHandler {
	return func(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
		if m.workspaceAllowed(w, r, mc, permission, right) {
			next(w, r, mc)
		}
	}
}

// workspaceAllowed is the HTTP door shared by named administration handlers and
// file-route wrappers. Named handlers retain their published operation prose.
func (m *Module) workspaceAllowed(w http.ResponseWriter, r *http.Request, mc api.ModuleContext, permission auth.Permission, right auth.TrusteeRight) bool {
	rec, err := m.loadWorkspaceRec(r.Context(), mc.Tenant, chi.URLParam(r, "ref"))
	if err != nil {
		writeRunErr(w, r, err)
		return false
	}
	if right == auth.TrusteeModify {
		if err := m.activePersonalHomeRefusal(r.Context(), mc, rec); err != nil {
			writeRunErr(w, r, err)
			return false
		}
	}
	if err := m.authorizeWorkspaceRight(r.Context(), mc, permission, right, mc.Resource); err != nil {
		var denied *runErr
		if errors.As(err, &denied) && denied.status == http.StatusForbidden && (permission == permWsAdmin || m.folderConcealed(r.Context(), mc, right, err)) {
			err = errWorkspaceNotFound
		}
		writeRunErr(w, r, err)
		return false
	}
	return true
}

// workspaceSetupOrConfigAllowed gates setup-command and project-config routes: on any
// folder owned by a person (user:<id>), only its owner is admitted (under the folder's
// read or write tier, so non-admin owners can inspect, set, approve and clear their own
// folder); on a folder nobody owns, folder administration (permWsAdmin) is required.
// Every denial conceals the folder as errWorkspaceNotFound.
func (m *Module) workspaceSetupOrConfigAllowed(w http.ResponseWriter, r *http.Request, mc api.ModuleContext, readOnly bool) (string, bool) {
	rec, err := m.loadWorkspaceRec(r.Context(), mc.Tenant, chi.URLParam(r, "ref"))
	if err != nil {
		writeRunErr(w, r, err)
		return "", false
	}
	owner, _, err := m.folderOwner(r.Context(), mc.Tenant, model.ID(rec.String(model.ColID)))
	if err != nil {
		writeRunErr(w, r, errors.Join(&runErr{http.StatusServiceUnavailable, "folder resource is unavailable"}, err))
		return "", false
	}
	perm, right := permWsWrite, auth.TrusteeWrite
	if readOnly {
		perm, right = permWsRead, auth.TrusteeRead
	}
	if strings.HasPrefix(owner, personalOwnerPrefix) {
		if personalFolderOwner(mc.Principal) != owner {
			writeRunErr(w, r, errWorkspaceNotFound)
			return "", false
		}
	} else {
		perm = permWsAdmin
	}
	if err := m.authorizeWorkspaceRight(r.Context(), mc, perm, right, mc.Resource); err != nil {
		var denied *runErr
		if errors.As(err, &denied) && denied.status == http.StatusForbidden {
			err = errWorkspaceNotFound
		}
		writeRunErr(w, r, err)
		return "", false
	}
	return owner, true
}

// activePersonalHomeRefusal conceals another active person's «My files» from folder
// administration, matching visibleWorkspaces: a person's own home does not exist for
// anyone else while they work in the organization; an administrator finds and
// administers only a leaver's home.
func (m *Module) activePersonalHomeRefusal(ctx context.Context, mc api.ModuleContext, rec model.Record) error {
	if rec.String(colWsPersonalRoot) == "" || m.Data == nil {
		return nil
	}
	owner, _, err := m.folderOwner(ctx, mc.Tenant, model.ID(rec.String(model.ColID)))
	if err != nil {
		return errors.Join(&runErr{http.StatusServiceUnavailable, "folder resource is unavailable"}, err)
	}
	if !strings.HasPrefix(owner, personalOwnerPrefix) || owner == personalFolderOwner(mc.Principal) {
		return nil
	}
	ownerID := model.ID(strings.TrimPrefix(owner, personalOwnerPrefix))
	if ownerID.IsZero() || m.peopleWhoLeft == nil {
		return errWorkspaceNotFound
	}
	left, err := m.peopleWhoLeft(ctx, mc.Tenant, []model.ID{ownerID})
	if err != nil {
		m.warnf("sessions: could not read who left the organization; another person's «My files» stays concealed", "err", redactErr(err))
		return errWorkspaceNotFound
	}
	if !left[ownerID] {
		return errWorkspaceNotFound
	}
	return nil
}

// folderConcealed reports whether a refusal err of right is one of a folder the caller
// reaches only through a grant and may not even read: the folder is then not theirs to
// know of, as another person's own folder is not (personalFolderAdmits).
// A caller who may read it is told that the right is refused.
func (m *Module) folderConcealed(ctx context.Context, mc api.ModuleContext, right auth.TrusteeRight, err error) bool {
	if !errors.Is(err, errFolderNotGranted) {
		return false
	}
	return right == auth.TrusteeRead || m.authorizeWorkspaceRight(ctx, mc, permWsRead, auth.TrusteeRead, mc.Resource) != nil
}

func (m *Module) authorizeWorkspaceRight(ctx context.Context, mc api.ModuleContext, permission auth.Permission, right auth.TrusteeRight, node auth.ResourceAttrs) error {
	return m.CheckFolderRight(ctx, m.Data, auth.Request{Principal: mc.Principal, Tenant: mc.Tenant, Permission: permission, Resource: node}, right, func(q auth.Request) error {
		if mc.Admission == nil || !mc.Admission(ctx, q) {
			return forbiddenErr("you do not have this right on the folder")
		}
		return nil
	})
}

// FolderGuard answers whether a stored grant guards a registered folder: it names the
// folder, or a folder above it, in an edition that authors folder grants. Below an
// administrator a grant is then the only way into that folder (F9). The governance
// module implements it; it reads with the engine's authority, as admission does.
type FolderGuard interface {
	FolderGuarded(ctx context.Context, tenant model.TenantID, folder model.ID) (bool, error)
}

// UseFolderGuard binds the folder guard before the module serves. Without one no folder
// is guarded: every folder is reached as the role allows, which is Community's shared
// folders (ruling 19).
func (m *Module) UseFolderGuard(g FolderGuard) { m.folderGuard = g }

// CheckFolderRight validates the stored anchor and asks both the published module
// action and the canonical Resource right. CedarAction replaces an action; one
// decision cannot enforce forbids on both. The caller retains decision evidence.
// In a folder a stored grant guards, a role below administrator no longer reaches it
// by its breadth (auth.RouteMetadata.RBACMinimumRole): only a grant does.
func (m *Module) CheckFolderRight(ctx context.Context, data api.ModuleData, request auth.Request, right auth.TrusteeRight, decide func(auth.Request) error) error {
	if data == nil {
		return &runErr{http.StatusServiceUnavailable, "folder resource is unavailable"}
	}
	var owned error
	personal := false
	if err := data.View(ctx, request.Tenant, func(sc store.Scope) error {
		resource, err := sc.Resources().Get(ctx, model.ID(request.Resource.ID))
		if err != nil {
			return err
		}
		if resource.Kind != "folder" {
			return store.ErrConflict
		}
		personal = strings.HasPrefix(resource.Owner, personalOwnerPrefix)
		owned = personalFolderAdmits(resource, request.Principal, right)
		return nil
	}); err != nil {
		// Closed either way; when the caller went away during the read, the 503 is
		// not an outage to report.
		auth.DecisionNotMade(ctx)
		return errors.Join(&runErr{http.StatusServiceUnavailable, "folder resource is unavailable"}, err)
	}
	if owned != nil {
		return owned
	}
	// A person's own folder is theirs by the owner rule above, never by a grant.
	raised := false
	if m.folderGuard != nil && !personal && (!request.Principal.Superadmin || !request.Principal.SessionScope().IsZero()) {
		guarded, err := m.folderGuard.FolderGuarded(ctx, request.Tenant, model.ID(request.Resource.ID))
		if err != nil {
			auth.DecisionNotMade(ctx)
			return errors.Join(&runErr{http.StatusServiceUnavailable, "folder grants are unavailable"}, err)
		}
		if guarded && auth.RoleRank(request.Route.RBACMinimumRole) < auth.RoleRank(auth.RoleAdmin) {
			request.Route.RBACMinimumRole = auth.RoleAdmin
			raised = true
		}
	}
	canonical, ok := right.Question(request.Principal, request.Tenant, request.Resource)
	if !ok || decide == nil {
		return auth.ErrRouteDenied
	}
	if err := decide(request); err != nil {
		return notGranted(raised, err)
	}
	request.Route.CedarAction = string(canonical.Permission)
	return notGranted(raised, decide(request))
}

// errFolderNotGranted marks a refusal in a folder reached only through a grant: the
// file routes then answer a caller who may not read the folder as if it did not exist
// (workspaceAllowed), where a launch, a terminal and SFTP keep their 403.
var errFolderNotGranted = errors.New("sessions: the folder is reached only through a grant")

// notGranted marks err, a refusal of CheckFolderRight, when the folder is guarded.
func notGranted(guarded bool, err error) error {
	if !guarded || err == nil {
		return err
	}
	return errors.Join(err, errFolderNotGranted)
}

// launchFolderRights are the rights a session exercises in a folder, as the file routes
// ask them for the same actions: it reads, and writes unless the mount is read-only.
// errFolderReadOnly refuses a session that would change a folder its launcher was granted to
// read only. The same session started Read only runs; the code lets a client offer that.
var errFolderReadOnly error = &codedRunErr{forbiddenErr("you can read this folder but not change it: start the session as Read only (what the agent may do), which reads the folder and changes nothing"), launchCodeFolderReadOnly}

// launchCodeFolderReadOnly is errFolderReadOnly's code.
const launchCodeFolderReadOnly = "folder_read_only"

func launchFolderRights(mountMode string) []auth.TrusteeRight {
	switch mountMode {
	case mountRO:
		return []auth.TrusteeRight{auth.TrusteeRead}
	case mountNoDelete:
		return []auth.TrusteeRight{auth.TrusteeRead, auth.TrusteeWrite, auth.TrusteeCreate}
	}
	return []auth.TrusteeRight{auth.TrusteeRead, auth.TrusteeWrite, auth.TrusteeCreate, auth.TrusteeErase}
}

// askWorkspaceRights is the launcher's question about the folder a session starts in:
// the module permission and the canonical right for each action it will take there, so a
// person cannot do through a session what the file routes refuse them. A session reads the
// folder's files, so its read asks the folder read and the content read:
// a person who may only list the folder starts no session in it. A session that runs Read
// only (readOnly: the plan permission mode, which the operating system confines to reading,
// child_launch.go) takes no other right there, so a person granted the folder to read starts
// it; asked for more, such a person is told to start it Read only. An unknown ref is
// left to the launch, which refuses it. admits is the caller's own admission: the request's
// for a person, the authorizer's for a launcher restored from a queue or the engine's resume.
func (m *Module) askWorkspaceRights(ctx context.Context, tenant model.TenantID, principal auth.Principal, admits func(auth.Request) bool) func(ref string, readOnly bool) error {
	return func(ref string, readOnly bool) error {
		rec, err := m.loadWorkspaceRec(ctx, tenant, ref)
		if err != nil {
			var missing *runErr
			if errors.As(err, &missing) && missing.status == http.StatusNotFound {
				return nil
			}
			return err
		}
		node := auth.ResourceAttrs{Kind: "resource", ID: rec.String(model.ColID)}
		return m.folderLaunchRefusal(ctx, tenant, principal, node, rec.String(colWsMountMode), readOnly, admits)
	}
}

// folderLaunchRefusal asks, for each action a session takes in the folder node mounted
// as mountMode, the module permission and the canonical right (askWorkspaceRights): nil
// when a session of principal may start there, else the first refusal. A Read only
// session (readOnly) asks only the reading; a person whose reading of the folder was
// granted but not its work is told so (errFolderReadOnly).
func (m *Module) folderLaunchRefusal(ctx context.Context, tenant model.TenantID, principal auth.Principal, node auth.ResourceAttrs, mountMode string, readOnly bool, admits func(auth.Request) bool) error {
	rights := launchFolderRights(mountMode)
	if readOnly {
		rights = rights[:1]
	}
	for i, right := range rights {
		permissions := []auth.Permission{permWsRead, permWsContent}
		if right.Verb != auth.VerbRead {
			permissions = []auth.Permission{permWsWrite}
		}
		for _, permission := range permissions {
			err := m.CheckFolderRight(ctx, m.Data, auth.Request{Principal: principal, Tenant: tenant, Permission: permission, Resource: node}, right, func(q auth.Request) error {
				if !admits(q) {
					if i > 0 {
						// The folder's reading was granted (rights[0] passed): its work was not.
						return errFolderReadOnly
					}
					return forbiddenErr("you do not have this right on the folder")
				}
				return nil
			})
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func (m *Module) handleCreateWorkspace(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if m.Data == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorBody("workspace registry not available"))
		return
	}
	var body createWorkspaceRequest
	if !decodeJSONBody(w, r, &body) {
		return
	}
	department := mc.Resource.WorkspaceID
	if department.IsZero() {
		department = model.ID(body.WorkspaceID)
	}
	var owner string
	if body.Owner != "" {
		// A module cannot read user rows, so the id's shape is all that is checked here: an
		// owner that is no one leaves a folder only its administrators find.
		id, err := model.ParseID(body.Owner)
		if err != nil {
			writeRunErr(w, r, badRequest("owner is the id of a person"))
			return
		}
		owner = personalOwnerPrefix + id.String()
	}
	dto, err := m.createWorkspace(api.DepartmentAuthority(r.Context(), mc), mc.Tenant, CreateWorkspaceParams{
		checkHostPaths: func(paths []string) error {
			return m.admitDepartmentFolderPaths(r.Context(), mc, department, paths, body.Owner, paths[0], body.MountMode)
		},
		Department: department,
		Owner:      owner,
		Backup:     body.Backup,
		Name:       body.Name, RootPath: body.RootPath, MountMode: body.MountMode,
		ContainerTarget: body.ContainerTarget, AllowSubpaths: body.AllowSubpaths,
		ReadOnlyFolders: body.ReadOnlyFolders,
		MaxReadBytes:    body.MaxReadBytes, DLPMode: body.DLPMode, DataClass: body.DataClass,
		Actor: mc.Principal.Actor(), ActorKind: mc.Principal.ActorKind(),
	})
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, dto)
}

// handlePatchWorkspace changes a workspace's name, read-only host folders, DLP mode or
// default permission.
// Requires workspace administrator permission; a setting left out is not changed
// and an empty folder array removes access.
func (m *Module) handlePatchWorkspace(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if !m.workspaceAllowed(w, r, mc, permWsAdmin, auth.TrusteeModify) {
		return
	}
	if m.Data == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorBody("workspace registry not available"))
		return
	}
	var body struct {
		Name              *string   `json:"name"`
		ReadOnlyFolders   *[]string `json:"read_only_folders"`
		Backup            *bool     `json:"backup"`
		RetentionDays     *int64    `json:"retention_days"`
		DataClass         *string   `json:"data_class"`
		DLPMode           *string   `json:"dlp_mode"`
		DefaultPermission *string   `json:"default_permission"`
	}
	if !decodeJSONBody(w, r, &body) {
		return
	}
	if body.Name == nil && body.ReadOnlyFolders == nil && body.DLPMode == nil && body.DefaultPermission == nil && body.DataClass == nil && body.Backup == nil && body.RetentionDays == nil {
		writeRunErr(w, r, badRequest("send name, read_only_folders, dlp_mode, default_permission, data_class, backup and/or retention_days"))
		return
	}
	mayRunUnrestricted := body.DefaultPermission != nil && m.mayRunUnrestricted(r.Context(), mc)
	dto, err := m.patchWorkspace(r.Context(), mc.Tenant, chi.URLParam(r, "ref"), body.Name, body.ReadOnlyFolders, body.DLPMode, body.DefaultPermission, mayRunUnrestricted, body.DataClass, body.Backup, body.RetentionDays, mc.Principal.Actor(), mc.Principal.ActorKind(), func(paths []string) error {
		return m.admitDepartmentFolderPaths(r.Context(), mc, mc.Resource.WorkspaceID, paths, "", "", mountRO)
	})
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, dto)
}

func (m *Module) handleListWorkspaces(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	// A person's first request for their folders makes their own (personal_folder.go);
	// ponytail: created on first use, not at the sign-in itself, so no sign-in hook
	// is needed; add one when a folder must exist before the person opens anything.
	if _, err := m.ensurePersonalFolder(folderRegistryContext(r.Context(), mc), mc.Tenant, mc.Principal); err != nil {
		m.warnf("sessions: could not make the personal folder", "err", redactErr(err))
	}
	q := listQuery(r)
	for _, column := range []string{colWsRootPath, colWsState} {
		if value := r.URL.Query().Get(column); value != "" {
			q.Filters = append(q.Filters, model.Filter{Column: column, Op: model.OpEq, Value: value})
		}
	}
	var out WorkspacePage
	var err error
	if r.URL.Query().Get("pagination") == "cursor" {
		out, err = m.listVisibleWorkspacePage(r.Context(), mc, q)
	} else {
		out, err = m.listWorkspaces(folderRegistryContext(r.Context(), mc), mc.Tenant, q)
		if err == nil {
			out.Items, err = m.visibleWorkspaces(r.Context(), mc, out.Items)
		}
	}
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	var page any = out
	if m.WorkspacePageView != nil {
		page, err = m.WorkspacePageView(r.Context(), mc, out)
		if err != nil {
			writeRunErr(w, r, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, page)
}

// WorkspacePage is the list envelope after the caller's folder check.
type WorkspacePage = api.ListResponse[workspaceDTO]

// folderRegistryContext is the context the folder registry is read with for mc's
// caller. The registry is the organization's ledger and carries no department, so the
// confined store refuses it whole and a person placed in a department saw no folder at
// all, their own included. For that person it is read, and their own folder
// made, with the engine's authority; visibleWorkspaces then keeps only the folders of
// their department and the organization's folders granted to them, so the registry
// itself never reaches them.
func folderRegistryContext(ctx context.Context, mc api.ModuleContext) context.Context {
	if _, confined := mc.Principal.ConfinedWorkspaceIn(mc.Tenant); confined {
		return api.EngineAuthority(ctx)
	}
	return ctx
}

// departmentFolders keeps the folders whose Resource the confined store gives back to
// the caller placed in a department: the folders of that department, their own folder
// among them, and the organization's folders a live grant names to them or to their
// department or a department above it (store.ConfinedReads, entry 1). Another
// department's folder and an ungranted tenant-wide one are not found there and are
// dropped. ctx is the request's own, so the store's confinement decides. An unconfined
// caller's items are returned unchanged.
func (m *Module) departmentFolders(ctx context.Context, mc api.ModuleContext, items []workspaceDTO) ([]workspaceDTO, error) {
	if _, confined := mc.Principal.ConfinedWorkspaceIn(mc.Tenant); !confined || len(items) == 0 {
		return items, nil
	}
	kept := items[:0]
	err := m.Data.View(ctx, mc.Tenant, func(sc store.Scope) error {
		for _, folder := range items {
			_, err := sc.Resources().Get(ctx, folder.ResourceID)
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			if err != nil {
				return err
			}
			kept = append(kept, folder)
		}
		return nil
	})
	return kept, err
}

// visibleWorkspaces keeps the folders the caller may read, and other people's
// folders only for an administrator of folders. Another person's home ("My files",
// the folder the engine makes for each person) is listed to nobody else while its
// person works in the organization, an administrator included: a person's home is
// theirs (EDITIONS S6). Once they left (removed, suspended or deactivated) their
// home, which keeps their work, is found by the administrators of folders, to hand
// it over or deregister it (J2), and its content stays theirs. A folder an
// administrator registered as one person's own is found by them too. A caller placed
// in a department is kept to that department's folders first (departmentFolders).
// It filters items in place and tells the caller, on each folder it keeps, what they
// may do with it and whose it is (folder_access.go).
func (m *Module) visibleWorkspaces(ctx context.Context, mc api.ModuleContext, items []workspaceDTO) ([]workspaceDTO, error) {
	items, err := m.departmentFolders(ctx, mc, items)
	if err != nil {
		return nil, err
	}
	// Read once, and only when the page holds another person's home.
	leaversHomes := sync.OnceValues(func() (map[model.ID]bool, error) {
		return m.homesOfPeopleWhoLeft(ctx, mc, items)
	})
	visible := items[:0]
	for _, folder := range items {
		if m.personalAllocationRefusal(mc.Tenant, folder.RootPath, folder.personalRoot, folder.WorkspaceRef) != nil {
			continue
		}
		node := auth.ResourceAttrs{Kind: "resource", ID: folder.ResourceID.String()}
		access := folderAccessRead
		err := m.authorizeWorkspaceRight(ctx, mc, permWsRead, auth.TrusteeRead, node)
		if missing := (*runErr)(nil); errors.As(err, &missing) && missing.status == http.StatusNotFound {
			if folder.personalRoot != "" {
				left, err := leaversHomes()
				if err != nil {
					return nil, err
				}
				if !left[folder.ResourceID] {
					// Another person's home: it does not exist for anyone else.
					continue
				}
			}
			// A folder registered as another person's own, or a leaver's home: its content
			// is not the caller's, but an administrator of folders still finds it, to
			// manage it.
			access = folderAccessManage
			err = m.authorizeWorkspaceRight(ctx, mc, permWsAdmin, auth.TrusteeModify, node)
		}
		if err == nil {
			if access == folderAccessRead && m.mayWorkIn(ctx, mc, folder) {
				access = folderAccessWork
			}
			folder.Access = access
			visible = append(visible, folder)
		} else {
			var denied *runErr
			if !errors.As(err, &denied) || (denied.status != http.StatusForbidden && (denied.status != http.StatusServiceUnavailable || (!errors.Is(err, store.ErrNotFound) && !errors.Is(err, store.ErrConflict)))) {
				return nil, err
			}
		}
	}
	if err := m.nameFolderOwners(ctx, mc, visible); err != nil {
		return nil, err
	}
	return visible, nil
}

// listVisibleWorkspacePage answers one cursor page of the folders the caller may
// see. The store's cursor is the last row it read, which can be a folder the caller
// may not see, so the page reads on until it holds limit visible folders or the
// store ends, and its cursor is the last folder it returns. A walk of every page
// reads each folder once, as the store's own pages would.
func (m *Module) listVisibleWorkspacePage(ctx context.Context, mc api.ModuleContext, q model.Query) (listResponse[workspaceDTO], error) {
	out := listResponse[workspaceDTO]{Items: []workspaceDTO{}}
	limit := -1
	for {
		page, err := m.listWorkspacePage(folderRegistryContext(ctx, mc), mc.Tenant, q)
		if err != nil {
			return listResponse[workspaceDTO]{}, err
		}
		if limit < 0 {
			// A page with more after it holds exactly the store's limit; one without
			// ends the walk here, whatever the limit.
			limit = len(page.Items)
		}
		visible, err := m.visibleWorkspaces(ctx, mc, page.Items)
		if err != nil {
			return listResponse[workspaceDTO]{}, err
		}
		if room := limit - len(out.Items); len(visible) > room {
			out.Items = append(out.Items, visible[:room]...)
			out.HasMore = true
			break
		}
		out.Items = append(out.Items, visible...)
		if !page.HasMore {
			break
		}
		if len(out.Items) == limit {
			out.HasMore = true
			break
		}
		q.Cursor = page.Cursor
	}
	if out.HasMore {
		out.Cursor = out.Items[len(out.Items)-1].ResourceID.String()
	}
	return out, nil
}

func (m *Module) handleGetWorkspace(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	dto, err := m.getWorkspace(r.Context(), mc.Tenant, chi.URLParam(r, "ref"))
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, dto)
}

func (m *Module) handleDeleteWorkspace(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if !m.workspaceAllowed(w, r, mc, permWsAdmin, auth.TrusteeModify) {
		return
	}
	if err := m.deleteWorkspace(r.Context(), mc.Tenant, chi.URLParam(r, "ref"), mc.Principal.Actor(), mc.Principal.ActorKind()); err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, deletedDTO{Deleted: true})
}

func (m *Module) handleListFiles(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	q := listQuery(r)
	out, err := m.listFiles(r.Context(), mc.Tenant, chi.URLParam(r, "ref"),
		r.URL.Query().Get("path"), q.Limit, q.Cursor, mc.Principal.Actor(), mc.Principal.ActorKind())
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (m *Module) handleStatFile(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	entry, err := m.statFile(r.Context(), mc.Tenant, chi.URLParam(r, "ref"),
		r.URL.Query().Get("path"), mc.Principal.Actor(), mc.Principal.ActorKind())
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, entry)
}

func (m *Module) handleReadFile(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	// ?rev=HEAD asks for the content git HEAD holds for the file instead (404 when the
	// workspace has no readable git history or HEAD has no such file).
	read := m.readFile
	switch rev := r.URL.Query().Get("rev"); rev {
	case "":
	case headRev:
		read = m.readFileAtHead
	default:
		writeRunErr(w, r, badRequest("rev must be HEAD"))
		return
	}
	resp, err := read(r.Context(), mc.Tenant, chi.URLParam(r, "ref"),
		r.URL.Query().Get("path"), mc.Principal.Actor(), mc.Principal.ActorKind())
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	if resp.ETag != "" {
		w.Header().Set("ETag", resp.ETag)
	}
	writeJSON(w, http.StatusOK, resp)
}

func (m *Module) handleWriteFile(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	content, err := io.ReadAll(io.LimitReader(r.Body, maxUploadBytes+1))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody("could not read request body"))
		return
	}
	if int64(len(content)) > maxUploadBytes {
		writeJSON(w, http.StatusRequestEntityTooLarge, errorBody("upload exceeds the hard size ceiling"))
		return
	}
	write := m.writeFileIf
	switch r.URL.Query().Get("documents") {
	case "":
	case "markdown":
		write = m.writeDocumentFile
	default:
		writeRunErr(w, r, badRequest("documents must be markdown or omitted"))
		return
	}
	cond := rawWriteCondition(r)
	resp, err := write(r.Context(), mc.Tenant, chi.URLParam(r, "ref"),
		r.URL.Query().Get("path"), content, mc.Principal.Actor(), mc.Principal.ActorKind(), cond)
	if err != nil {
		writeFileErr(w, r, err)
		return
	}
	if resp.ETag != "" {
		w.Header().Set("ETag", resp.ETag)
	}
	writeJSON(w, http.StatusOK, resp)
}

func (m *Module) handleMkdir(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	entry, err := m.mkdir(r.Context(), mc.Tenant, chi.URLParam(r, "ref"),
		r.URL.Query().Get("path"), mc.Principal.Actor(), mc.Principal.ActorKind())
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, entry)
}

func (m *Module) handleMoveFile(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	var body moveRequest
	if !decodeJSONBody(w, r, &body) {
		return
	}
	if err := m.moveFile(r.Context(), mc.Tenant, chi.URLParam(r, "ref"), body.From, body.To,
		r.Header.Get("If-Match"), mc.Principal.Actor(), mc.Principal.ActorKind()); err != nil {
		writeFileErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, movedDTO{Moved: true})
}

func (m *Module) handleDeleteFile(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	recursive := r.URL.Query().Get("recursive") == "true"
	if err := m.deleteFile(r.Context(), mc.Tenant, chi.URLParam(r, "ref"),
		r.URL.Query().Get("path"), recursive, mc.Principal.Actor(), mc.Principal.ActorKind()); err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, deletedDTO{Deleted: true})
}

// A department administrator subdivides host reach registered by a tenant
// administrator. Department membership alone never grants new host access.
func (m *Module) admitDepartmentFolderPaths(ctx context.Context, mc api.ModuleContext, department model.ID, paths []string, owner, root, mode string) error {
	_, confined := mc.Principal.ConfinedWorkspaceIn(mc.Tenant)
	if !confined && mc.Admits(ctx, permWsAdmin, auth.ResourceFor(permWsAdmin)) {
		return nil
	}
	if owner != "" {
		return forbiddenErr("Only a tenant administrator can grant host access or assign a folder owner.")
	}
	if mode == "" {
		mode = mountRW
	}
	canonical := append([]string(nil), paths...)
	return m.Data.View(api.DepartmentAuthority(ctx, mc), mc.Tenant, func(sc store.Scope) error {
		// Folder EntityRefs have no WorkspaceColumn; their department is on the Resource.
		if department.IsZero() && mc.Resource.ID != "" {
			resource, err := sc.Resources().Get(ctx, model.ID(mc.Resource.ID))
			if err != nil {
				return err
			}
			department = resource.WorkspaceID
		}
		if department.IsZero() {
			return forbiddenErr("Only a tenant administrator can grant host access or assign a folder owner.")
		}
		if len(canonical) == 0 {
			return nil
		}
		repo, err := sc.Ext(workspaceKind)
		if err != nil {
			return err
		}
		cursor := ""
		for {
			records, page, err := repo.List(ctx, model.Query{Limit: workspaceRegistryScanPage, Cursor: cursor})
			if err != nil {
				return err
			}
			for _, rec := range records {
				if rec.String(colWsState) != wsActive {
					continue
				}
				resource, err := sc.Resources().Get(ctx, model.ID(rec.String(model.ColID)))
				if err != nil {
					return err
				}
				if resource.WorkspaceID != department || resource.Owner != "" {
					continue
				}
				allow, err := decodeSubpaths(rec)
				if err != nil {
					return err
				}
				remaining := canonical[:0]
				for _, path := range canonical {
					at, under := pathRelation(path, rec.String(colWsRootPath))
					// Reference folders are read-only. A new root must also preserve
					// the registered root's write and delete restrictions.
					modeCovered := path != root || mode == mountRO || mode == rec.String(colWsMountMode) || rec.String(colWsMountMode) == mountRW
					if (!at && !under) || !underAllowedSubpath(rec.String(colWsRootPath), allow, path) || !modeCovered {
						remaining = append(remaining, path)
					}
				}
				canonical = remaining
			}
			if len(canonical) == 0 {
				return nil
			}
			if !page.HasMore {
				return forbiddenErr("The folder must be inside a registered department folder.")
			}
			if page.Cursor == "" || page.Cursor == cursor {
				return forbiddenErr("Department folder reach could not be established.")
			}
			cursor = page.Cursor
		}
	})
}
