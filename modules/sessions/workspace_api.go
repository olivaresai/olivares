// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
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
	// The collection scope is the registrar's own capability: ask it before folderRoutes
	// wraps the registrar, which carries only the folder door.
	create := reg
	if scoped, capable := reg.(api.CollectionScopeRouteRegistrar); capable {
		create = scoped.WithCollectionScope(api.CollectionScopeRef{WorkspaceBodyField: "workspace_id", WorkspaceQueryParam: "workspace_id"})
	}
	reg = m.folderRoutes(reg)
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
	create.Handle("POST", "/workspaces", permWsAdmin, m.handleCreateWorkspace)
	reg.Handle("GET", "/workspaces", permWsRead, m.handleListWorkspaces)
	reg.Handle("GET", "/workspace-candidates", permWsAdmin, m.handleWorkspaceCandidates)
	reg.Handle("GET", "/personal-folders-settings", permWsRead, m.handlePersonalFoldersSettings)
	reg.Handle("PUT", "/personal-folders-settings", permWsAdmin, m.handlePersonalFoldersSettings)
	reg.HandleEntity("GET", "/workspaces/{ref}", permWsRead, folder, m.handleGetWorkspace)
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
	m.gitTrustRoutes(reg, folder)
	m.sftpRoutes(reg, folder)
	m.folderBackupRoutes(reg, folder)
	m.workspaceCommandRoutes(reg, folder)
}

// folderRoutes is the one door of every route that takes a folder by its reference
// (/workspaces/{ref} and everything below it, here and in the editions that add routes
// there): a route mounted through it never answers differently for a folder the caller may
// not know of and for a reference that was never issued.
//
//   - A folder the caller may not see does not exist for them (folderHiddenFrom): the
//     engine answers it as an unknown reference, before any decision and before the
//     handler reads the body or looks up anything under the folder, on every verb.
//   - A route that concealed its refusals keeps concealing them, but for the ones it told
//     a reader of the folder (api.EntityRef.DeniedReadPermission); on any other route, a
//     refusal is told as 403 to a caller who sees the folder, and to a caller whose role
//     grants the route's permission nowhere, who is refused alike for every reference
//     (api.EntityRef.DeniedRoleDisclosed).
func (m *Module) folderRoutes(reg api.RouteRegistrar) api.RouteRegistrar {
	if _, done := reg.(folderRoutes); done {
		return reg
	}
	return folderRoutes{RouteRegistrar: reg, m: m}
}

type folderRoutes struct {
	api.RouteRegistrar
	m *Module
}

func (f folderRoutes) HandleEntity(method, pattern string, perm auth.Permission, ref api.EntityRef, h api.ModuleHandler) {
	if ref.Kind == workspaceKind {
		if !ref.ConcealDeniedAsNotFound {
			// A route that told its refusals keeps telling them to whoever sees the folder,
			// and a role's refusal alike for every reference; to nobody else.
			ref.ConcealDeniedAsNotFound = true
			ref.DeniedRoleDisclosed = true
			if ref.DeniedReadPermission == "" {
				ref.DeniedReadPermission = permWsRead
			}
		}
		// A route that concealed its refusals keeps exactly the ones it told (to a reader,
		// where it says so); a folder hidden from the caller is never one of them.
		if ref.DeniedReadPermission != "" {
			ref.DeniedReadReaches = f.m.readsFolder
		}
		if ref.HiddenFrom == nil { // a folder's backups widen the rule themselves (folderBackupsHiddenFrom)
			ref.HiddenFrom = f.m.folderHiddenFrom(folderManageRoutes[method+" "+pattern], perm)
		}
	}
	f.RouteRegistrar.HandleEntity(method, pattern, perm, ref, h)
}

// folderManageRoutes are the folder routes an administrator of folders uses on a folder
// that belongs to a person: a leaver's «My files» (opened, handed over or removed, its
// remote read and removed) and a folder an administrator registered for a person. Every
// other route on another person's folder is that person's alone (personalFolderAdmits,
// folderRegistrar, workspaceSetupOrConfigAllowed).
var folderManageRoutes = map[string]bool{
	http.MethodGet + " /workspaces/{ref}":           true,
	http.MethodPatch + " /workspaces/{ref}":         true,
	http.MethodDelete + " /workspaces/{ref}":        true,
	http.MethodGet + " /workspaces/{ref}/remote":    true,
	http.MethodDelete + " /workspaces/{ref}/remote": true,
}

// folderHiddenFrom is the rule that a folder the caller may not see does not exist for
// them (api.EntityRef.HiddenFrom): it is decided first, before the request's body is read
// and before anything under the folder is looked up, and a hidden folder is answered as a
// reference never issued, on every verb and in the same time. The caller sees a folder
// they may read (mayReadFolder: another person's own folder, a folder a stored grant
// guards from them, one their department or a stored rule keeps from them are not); on a
// manage route an administrator of folders also sees a shared folder they administer, a
// leaver's «My files» and a folder registered for a person, never another active person's
// «My files».
//
// What it answers cannot be told by how long it takes. A question about a folder that is there
// reads the folder's place and its rules, and one about an id nobody holds finds nothing to
// read. So an unknown reference is asked about as a stored folder that is hidden from the
// caller too, and both are refused after the same search for that folder (folderStandIns). A
// folder the caller sees is told as soon as it has been asked about.
//
// The attempt on a hidden folder stays in the authorization history as the refusal it is:
// the refusals of those questions (the folder's read, and perm, the route's own permission,
// on the folder) are kept with the caller and the folder, once the request has been
// answered (api.RecordAfterAnswer), so that keeping them adds nothing to the answer's time.
// Every path captures them alike; only a hidden folder's are kept.
func (m *Module) folderHiddenFrom(manage bool, perm auth.Permission) func(context.Context, auth.Principal, model.TenantID, auth.ResourceAttrs, model.Record) (bool, error) {
	return func(ctx context.Context, caller auth.Principal, tenant model.TenantID, res auth.ResourceAttrs, row model.Record) (bool, error) {
		if m.Data == nil {
			return false, nil // the handler answers the unavailable registry
		}
		known := row != nil
		id := model.NewID() // an id nobody holds: an unknown reference reads as a known one does
		if known {
			id = model.ID(row.String(model.ColID))
		}
		resource := model.Resource{Kind: "folder"}
		resource.ID = id
		found := false
		readResource := func(target model.ID) (model.Resource, bool, error) {
			var got model.Resource
			var ok bool
			err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
				r, err := sc.Resources().Get(ctx, target)
				if errors.Is(err, store.ErrNotFound) {
					return nil
				}
				if err != nil {
					return err
				}
				got, ok = r, true
				return nil
			})
			return got, ok, err
		}
		r, ok, err := readResource(id)
		if err != nil {
			return false, err
		}
		if ok {
			resource, found = r, true
		}
		// hidden asks every question about folder, whose registry row holds personalRoot, and
		// returns with its answer the refusals among theirs.
		hidden := func(folder model.Resource, personalRoot string) (bool, []auth.AuthorizationRecord, error) {
			target := res
			target.ID = folder.ID.String()
			target.WorkspaceID = ""
			reads, refusals, err := m.mayReadFolder(ctx, caller, tenant, target, folder, perm)
			if err != nil {
				return false, nil, err
			}
			if manage {
				administers := m.administersFolder(ctx, caller, tenant, target)
				left := m.ownerLeft(ctx, tenant, caller, folder.Owner)
				personal := strings.HasPrefix(folder.Owner, personalOwnerPrefix)
				if administers && (!personal || personalRoot == "" || left) {
					return false, nil, nil
				}
			}
			return !reads, refusals, nil
		}
		var refusals []auth.AuthorizationRecord
		if known {
			hides, refused, err := hidden(resource, row.String(colWsPersonalRoot))
			if err != nil || !found || !hides {
				return false, err
			}
			refusals = refused
		}
		// The reference is refused from here on, and nothing below decides anything. Both a
		// hidden folder and an unknown reference perform one stored-row and one absent-row
		// resource read, walk the same stand-ins, and evaluate the same number of hidden
		// folders.
		standIns, err := m.folderStandIns(ctx, tenant, caller)
		if err != nil {
			return false, err
		}
		// A person's own stand-in is asked about as their «My files», which an administrator of
		// folders does not see either while the person is active.
		asStandIn := func(folder model.Resource) (bool, error) {
			personalRoot := ""
			if strings.HasPrefix(folder.Owner, personalOwnerPrefix) {
				personalRoot = "1"
			}
			hides, _, err := hidden(folder, personalRoot)
			return hides, err
		}
		standIn := resource
		for _, folder := range standIns {
			hides, err := asStandIn(folder)
			if err != nil {
				return false, err
			}
			if standIn = folder; hides {
				break
			}
		}
		complementID := standIn.ID
		if known {
			complementID = model.NewID()
		}
		if _, _, err := readResource(complementID); err != nil {
			return false, err
		}
		if !known {
			_, err = asStandIn(standIn)
			return false, err
		}
		api.RecordAfterAnswer(ctx, refusals)
		return true, nil
	}
}

// folderStandIns are the stored folders among which folderHiddenFrom looks for one that is
// hidden from caller: the organization's four oldest shared folders, for a grant or a
// department may keep one of them from the caller, and then a person's own that is not the
// caller's, which is hidden from whoever is not its owner. A question that is refused takes
// another path than one that is allowed, so any folder would not do.
func (m *Module) folderStandIns(ctx context.Context, tenant model.TenantID, caller auth.Principal) ([]model.Resource, error) {
	var out []model.Resource
	err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		list := func(owner model.Filter, limit int) ([]model.Resource, error) {
			rows, _, err := sc.Resources().List(ctx, model.Query{Filters: []model.Filter{eq("kind", "folder"), owner}, Limit: limit})
			return rows, err
		}
		shared, err := list(model.Filter{Column: "owner", Op: model.OpEqOrUnset, Value: ""}, 4)
		if err != nil {
			return err
		}
		personal, err := list(model.Filter{Column: "owner", Op: model.OpLike, Value: personalOwnerPrefix + "%"}, 2)
		if err != nil {
			return err
		}
		own := personalFolderOwner(caller)
		personal = slices.DeleteFunc(personal, func(r model.Resource) bool { return r.Owner == own })
		out = append(shared, personal[:min(1, len(personal))]...)
		return nil
	})
	return out, err
}

// errFolderUndecided answers a folder whose questions the server could not evaluate, for a
// folder and an unknown reference alike: nobody said no, so it is neither a refusal nor a
// statement that the folder does not exist.
var errFolderUndecided = &runErr{http.StatusServiceUnavailable, "whether you may use this folder could not be decided; try again"}

// mayReadFolder asks whether caller may read the folder resource at res: the owner rule, a
// stored grant's guard and the read itself, as CheckFolderRight asks them, and perm, the
// route's own permission, when it is another. It asks every question of every folder, a
// person's own and one nobody holds included, so that its answer takes the same time
// whatever it is. The decisions are not recorded as the request's: their refusals are
// returned, for the caller to keep when the folder is hidden (folderHiddenFrom). An outage
// of the question is returned (errFolderUndecided), never taken for a refusal; a question
// left unanswered because the caller went away is the refusal it was before.
func (m *Module) mayReadFolder(ctx context.Context, caller auth.Principal, tenant model.TenantID, res auth.ResourceAttrs, resource model.Resource, perm auth.Permission) (bool, []auth.AuthorizationRecord, error) {
	var refusals []auth.AuthorizationRecord
	undecided := false
	probe := auth.WithAuthorizationRecording(ctx, func(record auth.AuthorizationRecord) {
		if record.Outcome == auth.EvidenceDeny {
			refusals = append(refusals, record)
		}
	})
	owned := personalFolderAdmits(resource, caller, auth.TrusteeRead)
	ownPersonal := strings.HasPrefix(resource.Owner, personalOwnerPrefix) && owned == nil
	request, _, err := m.guardedFolderRequest(probe, resource.ID, auth.Request{Principal: caller, Tenant: tenant, Permission: permWsRead, Resource: res}, !ownPersonal)
	if err != nil {
		return false, nil, err
	}
	if owned != nil && (!caller.Superadmin || !caller.SessionScope().IsZero()) && auth.RoleRank(request.Route.RBACMinimumRole) < auth.RoleRank(auth.RoleAdmin) {
		request.Route.RBACMinimumRole = auth.RoleAdmin
	}
	allows := func(q auth.Request) bool {
		if m.WorkAuthorizer == nil {
			return true
		}
		decision := m.WorkAuthorizer.Authorize(probe, q)
		undecided = undecided || decision.Undecided()
		return decision.Allow
	}
	canonical, asked := auth.TrusteeRead.Question(caller, tenant, res)
	module := allows(request)
	request.Route.CedarAction = string(canonical.Permission)
	content := allows(request)
	if perm != "" && perm != permWsRead {
		allows(auth.Request{
			Principal: caller, Tenant: tenant, Permission: perm, Resource: res,
			Route: auth.RouteMetadata{RBACMinimumRole: request.Route.RBACMinimumRole},
		})
	}
	if undecided && !auth.CallerLeft(ctx) {
		return false, nil, errFolderUndecided
	}
	return owned == nil && asked && module && content, refusals, nil
}

// administersFolder asks, without recording it, whether caller administers folders at res:
// the route's own decision, recorded, follows. Without the engine's authorizer it leaves
// that decision to the route.
func (m *Module) administersFolder(ctx context.Context, caller auth.Principal, tenant model.TenantID, res auth.ResourceAttrs) bool {
	if m.WorkAuthorizer == nil {
		return true
	}
	return m.WorkAuthorizer.Authorize(auth.WithAuthorizationRecording(ctx, nil), auth.Request{
		Principal: caller, Tenant: tenant, Permission: permWsAdmin, Resource: res,
	}).Allow
}

// ownerLeft reports whether owner, a folder's Resource.Owner, is a person who left the
// organization. It asks for any owner, a person or none, using caller's own account id
// when the folder has no human owner so that the account read walks an active account
// either way; an unreadable answer keeps the folder concealed.
func (m *Module) ownerLeft(ctx context.Context, tenant model.TenantID, caller auth.Principal, owner string) bool {
	if m.peopleWhoLeft == nil {
		return false
	}
	personal := strings.HasPrefix(owner, personalOwnerPrefix)
	person := model.ID(strings.TrimPrefix(owner, personalOwnerPrefix))
	if !personal || person.IsZero() {
		person = caller.UserID
		if person.IsZero() {
			person = model.NewID()
		}
	}
	left, err := m.peopleWhoLeft(ctx, tenant, []model.ID{person})
	if err != nil {
		m.warnf("sessions: could not read who left the organization; another person's «My files» stays concealed", "err", redactErr(err))
		return false
	}
	return personal && left[person]
}

// readsFolder is the module's rule for telling a refused request apart
// (api.EntityRef.DeniedReadReaches): a folder the door did not hide (folderHiddenFrom) is
// one the caller sees, so a refusal there is told; a reference never issued is not.
func (m *Module) readsFolder(_ context.Context, _ auth.Principal, _ model.TenantID, _ auth.ResourceAttrs, row model.Record) bool {
	return row != nil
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

// workspaceChangeAllowed is workspaceAllowed for the routes that change or remove the folder's
// registration. The context it answers carries the admitted folder, for the write of its
// record (withAdmittedFolder); the folder's person and department are read before the check.
func (m *Module) workspaceChangeAllowed(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) (context.Context, bool) {
	var owner string
	var department model.ID
	rec, err := m.loadWorkspaceRec(r.Context(), mc.Tenant, chi.URLParam(r, "ref"))
	if err == nil {
		if owner, department, err = m.folderOwner(r.Context(), mc.Tenant, recordID(rec)); err != nil {
			err = errors.Join(&runErr{http.StatusServiceUnavailable, "folder resource is unavailable"}, err)
		}
	}
	if err != nil {
		writeRunErr(w, r, err)
		return nil, false
	}
	if !m.workspaceAllowed(w, r, mc, permWsAdmin, auth.TrusteeModify) {
		return nil, false
	}
	return withAdmittedFolder(r.Context(), mc, recordID(rec), owner, department), true
}

// workspaceSetupOrConfigAllowed gates setup-command and project-config routes: on any
// folder owned by a person (user:<id>), only its owner is admitted (under the folder's
// read or write tier, so non-admin owners can inspect, set, approve and clear their own
// folder); on a folder nobody owns, folder administration (permWsAdmin) is required.
// Every denial conceals the folder as errWorkspaceNotFound. The context it answers carries
// the admitted folder, for the write of its record (withAdmittedFolder).
func (m *Module) workspaceSetupOrConfigAllowed(w http.ResponseWriter, r *http.Request, mc api.ModuleContext, readOnly bool) (context.Context, string, bool) {
	rec, err := m.loadWorkspaceRec(r.Context(), mc.Tenant, chi.URLParam(r, "ref"))
	if err != nil {
		writeRunErr(w, r, err)
		return nil, "", false
	}
	resource := recordID(rec)
	owner, department, err := m.folderOwner(r.Context(), mc.Tenant, resource)
	if err != nil {
		writeRunErr(w, r, errors.Join(&runErr{http.StatusServiceUnavailable, "folder resource is unavailable"}, err))
		return nil, "", false
	}
	perm, right := permWsWrite, auth.TrusteeWrite
	if readOnly {
		perm, right = permWsRead, auth.TrusteeRead
	}
	if strings.HasPrefix(owner, personalOwnerPrefix) {
		if personalFolderOwner(mc.Principal) != owner {
			writeRunErr(w, r, errWorkspaceNotFound)
			return nil, "", false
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
		return nil, "", false
	}
	return withAdmittedFolder(r.Context(), mc, resource, owner, department), owner, true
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
// folder, or a folder above it, in every license state of the server. Below an
// administrator a grant is then the only way into that folder (F9). The governance
// module implements it; it reads with the engine's authority, as admission does.
type FolderGuard interface {
	FolderGuarded(ctx context.Context, tenant model.TenantID, folder model.ID) (bool, error)
}

// UseFolderGuard binds the folder guard before the module serves. Without one no folder
// is guarded: every folder is reached as the role allows, which is Community's shared
// folders.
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
	var resource model.Resource
	if err := data.View(ctx, request.Tenant, func(sc store.Scope) error {
		var err error
		resource, err = sc.Resources().Get(ctx, model.ID(request.Resource.ID))
		if err != nil {
			return err
		}
		if resource.Kind != "folder" {
			return store.ErrConflict
		}
		return nil
	}); err != nil {
		// Closed either way; when the caller went away during the read, the 503 is
		// not an outage to report.
		auth.DecisionNotMade(ctx)
		return errors.Join(&runErr{http.StatusServiceUnavailable, "folder resource is unavailable"}, err)
	}
	return m.folderRightOn(ctx, resource, request, right, decide)
}

// folderRightOn is CheckFolderRight on the folder's resource, already read: the owner
// rule, the guard of a stored grant (F9), then the module permission and the canonical
// right.
func (m *Module) folderRightOn(ctx context.Context, resource model.Resource, request auth.Request, right auth.TrusteeRight, decide func(auth.Request) error) error {
	if owned := personalFolderAdmits(resource, request.Principal, right); owned != nil {
		return owned
	}
	// A person's own folder is theirs by the owner rule above, never by a grant.
	raised := false
	if !strings.HasPrefix(resource.Owner, personalOwnerPrefix) {
		var err error
		if request, raised, err = m.guardedFolderRequest(ctx, resource.ID, request, true); err != nil {
			return err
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

// guardedFolderRequest asks whether a stored grant guards folder, and when it does and
// applies, raises request to what a grant alone reaches (F9): below an administrator, only
// a grant. raised says so.
func (m *Module) guardedFolderRequest(ctx context.Context, folder model.ID, request auth.Request, applies bool) (auth.Request, bool, error) {
	if m.folderGuard == nil || ctx.Value(folderGuardOff{}) != nil || (request.Principal.Superadmin && request.Principal.SessionScope().IsZero()) {
		return request, false, nil
	}
	guarded, err := m.folderGuard.FolderGuarded(ctx, request.Tenant, folder)
	if err != nil {
		auth.DecisionNotMade(ctx)
		return request, false, errors.Join(&runErr{http.StatusServiceUnavailable, "folder grants are unavailable"}, err)
	}
	if !applies || !guarded || auth.RoleRank(request.Route.RBACMinimumRole) >= auth.RoleRank(auth.RoleAdmin) {
		return request, false, nil
	}
	request.Route.RBACMinimumRole = auth.RoleAdmin
	return request, true, nil
}

// errFolderNotGranted marks a refusal in a folder reached only through a grant: a caller
// who may not read the folder is answered as if it did not exist (workspaceAllowed,
// concealUnreadFolder); the folder door (folderHiddenFrom) and a launch (seenFolder) have
// already answered such a caller so.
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
// it; asked for more, such a person is told to start it Read only. A folder the caller may
// not see, and a ref never registered, are refused alike (seenFolder). admits is the caller's
// own admission: the request's for a person, the authorizer's for a launcher restored from a
// queue or the engine's resume.
func (m *Module) askWorkspaceRights(ctx context.Context, tenant model.TenantID, principal auth.Principal, admits func(auth.Request) bool) func(ref string, readOnly bool) error {
	return func(ref string, readOnly bool) error {
		rec, err := m.seenFolder(ctx, tenant, principal, ref)
		if err != nil {
			return err
		}
		node := auth.ResourceAttrs{Kind: "resource", ID: rec.String(model.ColID)}
		return m.folderLaunchRefusal(ctx, tenant, principal, node, rec.String(colWsMountMode), readOnly, admits)
	}
}

// errFolderRefUnknown answers a folder named in a request's body or query that was never
// registered, and one the caller may not see, alike.
var errFolderRefUnknown = badRequest("workspace_ref is not a registered workspace")

// seenFolder reads the folder that ref, taken from a request's body or query, names, under
// the rule the folder routes' door applies to one in the path (folderHiddenFrom): a folder
// the caller may not see and a ref never registered are both errFolderRefUnknown, after
// the same work. What the caller sees is what their folder listing shows them: the folders
// they may read and, to an administrator of folders, the ones they manage; the caller's
// rights in a folder they see are asked after (folderLaunchRefusal).
//
// The folder is read twice, for every ref alike: as the door reads it, with the engine's
// authority, to ask about it and keep the refusal of an attempt on it; and as the caller's
// own store gives it, which for a person confined to a department holds no other
// department's folder. The folder is seen only when both find it and the door's rule shows it.
func (m *Module) seenFolder(ctx context.Context, tenant model.TenantID, principal auth.Principal, ref string) (model.Record, error) {
	if strings.TrimSpace(ref) == "" {
		return nil, badRequest("workspace ref required")
	}
	if m.Data == nil {
		return nil, &runErr{http.StatusServiceUnavailable, "workspace registry not available"}
	}
	find := func(ctx context.Context) (model.Record, error) {
		var rec model.Record
		err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
			repo, err := sc.Ext(workspaceKind)
			if err != nil {
				return err
			}
			rec, err = findWorkspaceRec(ctx, repo, ref)
			if errors.Is(err, errWorkspaceNotFound) {
				rec = nil
				return nil
			}
			return err
		})
		return rec, err
	}
	engine := api.EngineAuthority(ctx)
	row, err := find(engine)
	if err != nil {
		return nil, err
	}
	rec, err := find(ctx)
	if err != nil {
		return nil, err
	}
	node := auth.ResourceAttrs{Kind: "resource", ID: model.NewID().String()}
	if row != nil {
		node.ID = row.String(model.ColID)
	}
	hidden, err := m.folderHiddenFrom(true, permWsRead)(engine, principal, tenant, node, row)
	if err != nil {
		return nil, err
	}
	if rec == nil || row == nil || hidden || rec.String(model.ColID) != row.String(model.ColID) {
		return nil, errFolderRefUnknown
	}
	return rec, nil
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

// refuseSessionFolderChange refuses a session that would add, change or remove a
// folder. A session acts with its person's rights, and the folder it was started in is
// what keeps it from the rest of the host: a session that could register a path, or
// loosen a folder's rules, would choose its own confinement. An API token bound to an
// agent is not a session and keeps the rights it was issued with.
func refuseSessionFolderChange(mc api.ModuleContext) error {
	if mc.Principal.SessionIdentity != "" {
		return forbiddenErr("a person adds, changes and removes folders, not a session")
	}
	return nil
}

func (m *Module) handleCreateWorkspace(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if err := refuseSessionFolderChange(mc); err != nil {
		writeRunErr(w, r, err)
		return
	}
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
	if !department.IsZero() {
		isDefault := false
		_ = m.Data.View(r.Context(), mc.Tenant, func(sc store.Scope) error {
			if ws, err := sc.Workspaces().Get(r.Context(), department); err == nil && ws.Slug == model.DefaultWorkspaceSlug {
				isDefault = true
			}
			return nil
		})
		if !isDefault {
			if err := m.businessEdition(mc, "departments", "Departments"); err != nil {
				writeRunErr(w, r, err)
				return
			}
		}
	}
	if dlp := strings.TrimSpace(body.DLPMode); dlp != "" && dlp != dlpOff {
		if err := mc.GatedRouteEdition(http.MethodPost, "/v1/m/security"); err != nil {
			writeRunErr(w, r, err)
			return
		}
	}
	if strings.TrimSpace(body.DataClass) != "" {
		if err := m.businessEdition(mc, "compliance", "Data classification"); err != nil {
			writeRunErr(w, r, err)
			return
		}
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
	if err := refuseSessionFolderChange(mc); err != nil {
		writeRunErr(w, r, err)
		return
	}
	ctx, ok := m.workspaceChangeAllowed(w, r, mc)
	if !ok {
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
	if body.DLPMode != nil {
		if dlp := strings.TrimSpace(*body.DLPMode); dlp != "" && dlp != dlpOff {
			if err := mc.GatedRouteEdition(http.MethodPost, "/v1/m/security"); err != nil {
				writeRunErr(w, r, err)
				return
			}
		}
	}
	if (body.RetentionDays != nil && *body.RetentionDays > 0) || (body.DataClass != nil && strings.TrimSpace(*body.DataClass) != "") {
		if err := m.businessEdition(mc, "compliance", "Retention and data classification"); err != nil {
			writeRunErr(w, r, err)
			return
		}
	}
	mayRunUnrestricted := body.DefaultPermission != nil && m.mayRunUnrestricted(r.Context(), mc)
	dto, err := m.patchWorkspace(ctx, mc.Tenant, chi.URLParam(r, "ref"), body.Name, body.ReadOnlyFolders, body.DLPMode, body.DefaultPermission, mayRunUnrestricted, body.DataClass, body.Backup, body.RetentionDays, mc.Principal.Actor(), mc.Principal.ActorKind(), func(paths []string) error {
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
// theirs. Once they left (removed, suspended or deactivated) their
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
		probeCtx := auth.WithAuthorizationRecording(ctx, nil)
		access := folderAccessRead
		err := m.authorizeWorkspaceRight(probeCtx, mc, permWsRead, auth.TrusteeRead, node)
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
			folder.OwnerLeft = folder.personalRoot != ""
			err = m.authorizeWorkspaceRight(probeCtx, mc, permWsAdmin, auth.TrusteeModify, node)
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

// handleGetWorkspace reads one folder the caller may read. A folder the folder list shows
// the caller only to manage (the «My files» of a person who left, a folder registered as
// another person's own) is read as that list shows it, with its access manage: what is
// listed opens, and its files stay its owner's.
func (m *Module) handleGetWorkspace(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if m.authorizeWorkspaceRight(r.Context(), mc, permWsRead, auth.TrusteeRead, mc.Resource) != nil {
		if managed, ok := m.managedFolder(r.Context(), mc, chi.URLParam(r, "ref")); ok {
			writeJSON(w, http.StatusOK, managed)
			return
		}
	}
	if !m.workspaceAllowed(w, r, mc, permWsRead, auth.TrusteeRead) {
		return
	}
	dto, err := m.getWorkspace(r.Context(), mc.Tenant, chi.URLParam(r, "ref"))
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, dto)
}

// managedFolder is ref as the folder list shows it to the caller, when it shows it only
// to manage. Anything else, or a read that fails, is not one.
func (m *Module) managedFolder(ctx context.Context, mc api.ModuleContext, ref string) (workspaceDTO, bool) {
	dto, err := m.getWorkspace(ctx, mc.Tenant, ref)
	if err != nil {
		return workspaceDTO{}, false
	}
	seen, err := m.visibleWorkspaces(ctx, mc, []workspaceDTO{dto})
	if err != nil || len(seen) != 1 || seen[0].Access != folderAccessManage {
		return workspaceDTO{}, false
	}
	return seen[0], true
}

func (m *Module) handleDeleteWorkspace(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if err := refuseSessionFolderChange(mc); err != nil {
		writeRunErr(w, r, err)
		return
	}
	ctx, ok := m.workspaceChangeAllowed(w, r, mc)
	if !ok {
		return
	}
	if err := m.deleteWorkspace(ctx, mc.Tenant, chi.URLParam(r, "ref"), mc.Principal.Actor(), mc.Principal.ActorKind()); err != nil {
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
	resp, err := write(withActingUser(r.Context(), mc.Principal), mc.Tenant, chi.URLParam(r, "ref"),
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
	entry, err := m.mkdir(withActingUser(r.Context(), mc.Principal), mc.Tenant, chi.URLParam(r, "ref"),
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
	if err := m.moveFile(withActingUser(r.Context(), mc.Principal), mc.Tenant, chi.URLParam(r, "ref"), body.From, body.To,
		rawWriteCondition(r), mc.Principal.Actor(), mc.Principal.ActorKind()); err != nil {
		writeFileErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, movedDTO{Moved: true})
}

func (m *Module) handleDeleteFile(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	recursive := r.URL.Query().Get("recursive") == "true"
	if err := m.deleteFile(withActingUser(r.Context(), mc.Principal), mc.Tenant, chi.URLParam(r, "ref"),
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
