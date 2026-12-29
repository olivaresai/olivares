// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/confine"
	"github.com/olivaresai/olivares/sdk/gitlayout"
)

// workspace.go is the governed workspace plane: the registry CRUD, the
// ref→path RESOLUTION that launch consumes, and the file operations
// (list/stat/read/write/mkdir/move/delete) — each jailed to the workspace root,
// size-bounded, DLP-classified on read, and audit-anchored. The host filesystem is
// accessed via os here in the control-plane process; the jail (workspace_fs.go) is
// the single confinement point.

// maxListPage bounds one directory page (a workspace dir can be huge; the client
// paginates by name).
const (
	defaultListPage = 500
	maxListPage     = 2000
)

// resolvedWorkspace is a workspace row resolved for use: its canonical root and the
// governed policy. rootReal is EvalSymlinks-resolved so the jail compares real paths.
type resolvedWorkspace struct {
	setupCommand        string
	setupApproval       *workspaceSetupApproval
	id                  model.ID
	ref                 string
	rootReal            string
	mountMode           string
	containerTgt        string
	dlpMode             string
	maxReadBytes        int64
	retentionDays       int64
	allowSubpaths       []string
	readOnlyFolders     []string
	heldReadOnlyFolders []string
	readOnlyHandles     []*os.File
	// root is the folder's root as it was judged (resolveWorkspace): every file
	// operation goes through it, never through the directory its name leads to later.
	// close releases it.
	root *os.Root
	// folder is the same directory as a launch handle (resolveLaunchWorkspace): a child
	// in the folder is granted it and started in it (LaunchSpec.ConfinementFolder).
	folder *os.File
	// protect are this node's protected paths (WithConfinement), which no command of the
	// engine's own that works in the folder is granted either (heldGit).
	protect []string
	// ownRun is the run whose own folder this is, for a folder no registration holds
	// (terminal_run.go); "" for a registered folder.
	ownRun string
	// personal is a person's own "My files", the folder the engine allocated to them
	// (personal_folder.go), whose content is its owner's alone.
	personal bool
	// owner is Resource.Owner ("user:<id>" for a person's own folder, "" for shared).
	// On an owned folder, only the owner's approval counts at launch.
	owner string
	// underHold is a folder a legal hold covers, resolved for a program started in it
	// (resolveLaunchWorkspace): mounted read-only, with confinement and truncation
	// protection required, and every Git change refused with the hold's 423.
	underHold bool
	// git is the folder's Git layout as it was read when the folder was judged (judgeGit):
	// empty for a folder that is no Git folder, nil where nothing judged it.
	git *gitlayout.Layout
	// gitUnderHold are the Git directories of that layout, outside the folder, that a legal hold
	// covers: the folder is a linked worktree of a held repository (legal_hold_linked_git.go).
	gitUnderHold []string
}

// shared reports a folder other people may work in: every registered folder but a person's
// own "My files" (personal_folder.go: its content is its owner's alone) and a session's own
// folder (terminal_run.go: its launcher's alone). On a server of more than one person, a
// folder granted to everyone (Community's default) is one. A folder an administrator
// registered for one owner counts as shared: what it holds is not read here, and the guard
// only keeps its Git hooks and configuration from being written from a terminal.
func (ws *resolvedWorkspace) shared() bool { return !ws.personal && ws.ownRun == "" }

// CreateWorkspaceParams is the validated input to register a workspace.
type CreateWorkspaceParams struct {
	// Bind request admission to the canonical paths persisted below. Internal
	// engine registrations have no request-bound check.
	checkHostPaths func([]string) error
	// personal is a person's own folder the engine registers (personal_folder.go): it
	// may lie in its tenant's part of the personal files root, inside the data directory.
	personal bool
	// Department is the department the folder belongs to; empty is the tenant.
	Department      model.ID
	Backup          *bool
	Name            string
	RootPath        string
	MountMode       string
	ContainerTarget string
	AllowSubpaths   []string
	ReadOnlyFolders []string
	MaxReadBytes    int64
	DataClass       string
	DLPMode         string
	// Owner makes the folder a person's own (personal_folder.go); empty is an
	// ordinary folder.
	Owner     string
	Actor     string
	ActorKind string
}

// createWorkspace validates the registration, canonicalizes the host root (which MUST
// exist and be a directory), persists the row, and seals a register audit.
func (m *Module) createWorkspace(ctx context.Context, tenant model.TenantID, p CreateWorkspaceParams) (workspaceDTO, error) {
	if err := validateDataClass(p.DataClass); err != nil {
		return workspaceDTO{}, err
	}
	if err := validateWorkspace(&p); err != nil {
		return workspaceDTO{}, err
	}
	roInputs, folders, err := m.normalizeWorkspaceReadOnlyFolderInputs(p.ReadOnlyFolders)
	if err != nil {
		return workspaceDTO{}, err
	}
	foldersJSON, _ := json.Marshal(folders)
	// The root must be an absolute, existing directory; we store its CANONICAL real
	// path so a later symlink swap cannot redirect the jail.
	// The refusals name the folder as the person typed it (SC 09b item 7): the field
	// name root_path means nothing on the New session form.
	rootReal, info, err := resolveRoot(p.RootPath)
	switch {
	case errors.Is(err, errRootNotResponding):
		return workspaceDTO{}, rootNotResponding(p.RootPath)
	case rootReal == "":
		return workspaceDTO{}, badRequest(fmt.Sprintf("The folder %s does not exist or cannot be opened on this server. Choose an existing folder.", p.RootPath))
	case err != nil || !info.IsDir():
		return workspaceDTO{}, badRequest(fmt.Sprintf("%s is a file, not a folder.", p.RootPath))
	}
	if p.personal && rootReal != p.RootPath {
		return workspaceDTO{}, badRequest("the personal allocation path changed before registration")
	}
	if t := m.serverDataTouched(tenant, rootReal, p.personal); t.touches() {
		return workspaceDTO{}, m.serverDataRefusalAtRegistration(p.RootPath, t)
	}
	held, herr := openRoot(rootReal)
	switch {
	case errors.Is(herr, errRootChanged):
		return workspaceDTO{}, badRequest("The folder changed while it was opened; try again.")
	case errors.Is(herr, fs.ErrPermission):
		// Leave permission and SELinux label checks to selinuxFolderLabelRefusal and the write probe below.
	case herr != nil:
		m.warnf("sessions: could not open folder to verify its filesystem type; allowing registration", "path", rootReal, "err", redactErr(herr))
	default:
		fsName, isKernel, kerr := rootKernelVirtualFS(held)
		_ = held.Close()
		if isKernel {
			return workspaceDTO{}, m.serverDataRefusalAtRegistration(p.RootPath, folderTouch{fsName, touchIs, touchKernelFS})
		}
		if kerr != nil {
			m.warnf("sessions: could not verify folder filesystem type; allowing registration", "path", rootReal, "err", redactErr(kerr))
		}
	}
	personalRoot := ""
	if p.personal {
		personalRoot = rootReal
	}
	if err := m.validateWorkspaceReadOnlyFoldersServerData(tenant, personalRoot, roInputs); err != nil {
		return workspaceDTO{}, err
	}
	if p.checkHostPaths != nil {
		if err := p.checkHostPaths(append([]string{rootReal}, folders...)); err != nil {
			return workspaceDTO{}, err
		}
	}
	// Nor over another organization's or person's folder (workspace_folder_overlap.go), as
	// registered at this moment. Asked only of a caller who may register this folder: the
	// answer says that someone else registered a folder there.
	registered, err := m.registeredFolders(tenant, true)
	if err != nil {
		return workspaceDTO{}, fmt.Errorf("read the registered folders: %w", err)
	}
	if t := folderOverlap(registered, tenant, "", p.Owner, rootReal); t.touches() {
		return workspaceDTO{}, m.serverDataRefusalAtRegistration(p.RootPath, t)
	}
	// Nor inside a root of people's homes, over another person's or organization's named profile
	// home, nor, on a server of several people, over the HOME of a shared profile, which keeps
	// each person's home on it (persons_homes.go).
	if t, touches := m.peoplesHomesTouchedFor(ctx, tenant, p.Owner, rootReal); touches {
		return workspaceDTO{}, errFolderOverPeoplesHomes(p.RootPath, t)
	}
	if err := m.validateWorkspaceReadOnlyFoldersAccess(ctx, tenant, "", p.Owner, registered, roInputs); err != nil {
		return workspaceDTO{}, err
	}
	if err := m.guardRecordsRegistration(ctx, tenant, rootReal); err != nil {
		return workspaceDTO{}, err
	}
	// A folder whose SELinux type the engine may not use is refused from its label, before the probe
	// below would be refused by the policy (and logged as a denial).
	if selinuxErr := selinuxFolderLabelRefusal(http.StatusForbidden, p.RootPath, rootReal, p.MountMode != mountRO, "add", "add the folder again"); selinuxErr != nil {
		return workspaceDTO{}, selinuxErr
	}
	if p.MountMode != mountRO {
		// Probe as the engine user: mode bits alone miss ACLs and read-only mounts.
		probe, err := os.MkdirTemp(rootReal, ".olivares-write-check-")
		if err != nil {
			if selinuxErr := selinuxFolderRefusalErr(http.StatusForbidden, p.RootPath, rootReal, err, true, "add", "add the folder again"); selinuxErr != nil {
				// The owner, mode and ACL let the engine user in: enforcing SELinux policy keeps it out.
				return workspaceDTO{}, selinuxErr
			}
			if errors.Is(err, fs.ErrPermission) {
				// Its own code: the folder's permissions refuse the engine's user, which is
				// neither a role refusal nor SELinux (folder_selinux_denied) — a client says the
				// engine's reason and remedy, never «not authorized».
				message := fmt.Sprintf("The folder %s is not writable by the engine user (UID %d). Grant this user write and search access to the folder, or choose another folder.", p.RootPath, os.Geteuid())
				return workspaceDTO{}, errors.Join(&codedRunErr{&runErr{http.StatusForbidden, message}, folderNotWritableCode}, err)
			}
			message := fmt.Sprintf("The folder %s cannot be written by the engine user (UID %d). Check that the filesystem is writable and has free space, or choose another folder.", p.RootPath, os.Geteuid())
			// Keep the OS cause for diagnosis; the HTTP mapper sends only the message.
			return workspaceDTO{}, errors.Join(&runErr{http.StatusBadRequest, message}, err)
		}
		if err := os.Remove(probe); err != nil {
			return workspaceDTO{}, fmt.Errorf("remove workspace write check: %w", err)
		}
	} else if err := listRoot(rootReal); err != nil {
		// A read-only folder is listed, never written. Refused here only for its SELinux label, the
		// cause a person cannot see; any other cause stays as it was, at its first use.
		if selinuxErr := selinuxFolderRefusalErr(http.StatusForbidden, p.RootPath, rootReal, err, false, "add", "add the folder again"); selinuxErr != nil {
			return workspaceDTO{}, selinuxErr
		}
	}

	ref := string(model.NewID())
	subpathsJSON, err := encodeSubpaths(p.AllowSubpaths)
	if err != nil {
		return workspaceDTO{}, badRequest("invalid allow_subpaths")
	}

	var out workspaceDTO
	err = m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(workspaceKind)
		if err != nil {
			return err
		}
		// An active registration holds its folder. A disabled one does not, as for folder
		// discovery, snapshots and the registry: the folder may be registered again.
		existing, _, err := repo.List(ctx, model.Query{
			Filters: []model.Filter{eq(colWsRootPath, rootReal), eq(colWsState, wsActive)},
			Limit:   1,
		})
		if err != nil {
			return err
		}
		if len(existing) > 0 {
			return duplicateWorkspaceRootErr(p.RootPath, existing[0])
		}
		row := model.Record{
			colWsRef:             ref,
			colWsRootPath:        rootReal,
			colWsMountMode:       p.MountMode,
			colWsContainerTgt:    p.ContainerTarget,
			colWsDataClass:       p.DataClass,
			colWsDLPMode:         p.DLPMode,
			colWsState:           wsActive,
			colWsReadOnlyFolders: string(foldersJSON),
		}
		if p.personal {
			row[colWsPersonalRoot] = rootReal
		}
		if p.Backup != nil {
			row[colWsBackup] = *p.Backup
		}
		displayName := strings.TrimSpace(p.Name)
		if displayName == "" {
			displayName = defaultWorkspaceName(rootReal)
		}
		setIf(row, colWsName, displayName)
		if subpathsJSON != "" {
			row[colWsAllowSubpaths] = subpathsJSON
		}
		if p.MaxReadBytes > 0 {
			row[colWsMaxReadBytes] = p.MaxReadBytes
		}
		// Use one ID for the registered folder and its Resource anchor. The
		// resource tree, grants, filters and forbids then govern the real folder.
		name := displayName
		if name == "" {
			name = ref
		}
		if !p.Department.IsZero() {
			department, err := sc.Workspaces().Get(ctx, p.Department)
			if err != nil || department.Status != model.StatusActive {
				return badRequest("The department does not exist or is not active.")
			}
		}
		resource, err := sc.Resources().Create(ctx, model.Resource{
			Name: name, Kind: "folder", URI: model.FolderRegistryURIPrefix + ref, Owner: p.Owner, WorkspaceID: p.Department,
		})
		if err != nil {
			return err
		}
		created, err := repo.CreateWithID(ctx, resource.ID, row)
		if err != nil {
			return err
		}
		wsID := model.ID(created.String(model.ColID))
		// Seal the registration ATOMICALLY with the insert (deny-closed: if the audit
		// cannot be appended, the whole registration rolls back — no row granting
		// filesystem reach without evidence).
		grantHash := ""
		if len(folders) > 0 {
			grantHash = sha256Hex(foldersJSON)
		}
		if aerr := appendWorkspaceAudit(ctx, sc, wsMutationInput{
			workspaceID: wsID, workspaceRef: ref, op: "register", path: rootReal,
			actor: p.Actor, actorKind: p.ActorKind, contentHash: grantHash,
		}); aerr != nil {
			return aerr
		}
		out, err = toWorkspaceDTOForOwner(created, p.Owner)
		return err
	})
	if err != nil {
		return workspaceDTO{}, err
	}
	m.rt.folderIndex.forget()
	return out, nil
}

// duplicateWorkspaceRootErr refuses a second registration of a canonical host path
// already registered in the same organization, naming the existing workspace so the
// operator knows which entry already owns the folder.
func duplicateWorkspaceRootErr(typedPath string, existing model.Record) error {
	ref := existing.String(colWsRef)
	if name := strings.TrimSpace(existing.String(colWsName)); name != "" {
		return conflictErr(fmt.Sprintf("The folder %s is already registered as %q (%s).", typedPath, name, ref))
	}
	return conflictErr(fmt.Sprintf("The folder %s is already registered (%s).", typedPath, ref))
}

// listWorkspaces returns the tenant's workspaces, most-recent first.
func (m *Module) listWorkspaces(ctx context.Context, tenant model.TenantID, q model.Query) (listResponse[workspaceDTO], error) {
	q.Cursor = ""
	q.Sort = []model.Sort{{Column: model.ColCreatedAt, Desc: true}}
	out, err := m.listWorkspacePage(ctx, tenant, q)
	out.Cursor = ""
	return out, err
}

// listWorkspacePage preserves the store's cursor for callers that opt into ID ordering.
func (m *Module) listWorkspacePage(ctx context.Context, tenant model.TenantID, q model.Query) (listResponse[workspaceDTO], error) {
	out := listResponse[workspaceDTO]{Items: []workspaceDTO{}}
	err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(workspaceKind)
		if err != nil {
			return err
		}
		recs, page, err := repo.List(ctx, q)
		if err != nil {
			return err
		}
		for _, rec := range recs {
			owner := ""
			if res, rerr := sc.Resources().Get(ctx, model.ID(rec.String(model.ColID))); rerr == nil {
				owner = res.Owner
			}
			dto, err := toWorkspaceDTOForOwner(rec, owner)
			if err != nil {
				return err
			}
			out.Items = append(out.Items, dto)
		}
		out.HasMore = page.HasMore
		out.Cursor = page.Cursor
		return nil
	})
	if err != nil {
		return listResponse[workspaceDTO]{}, err
	}
	return out, nil
}

// getWorkspace returns one workspace by ref.
func (m *Module) getWorkspace(ctx context.Context, tenant model.TenantID, ref string) (workspaceDTO, error) {
	rec, owner, err := m.loadWorkspaceRecWithOwner(ctx, tenant, ref)
	if err != nil {
		return workspaceDTO{}, err
	}
	return toWorkspaceDTOForOwner(rec, owner)
}

// deleteWorkspace removes a workspace registration. It NEVER touches host files (only
// the registration). The Resource anchor remains: other registered folders may
// inherit grants through it. The deregister audit and row delete are ATOMIC (deny-closed:
// no deregistration without recorded evidence).
func (m *Module) deleteWorkspace(ctx context.Context, tenant model.TenantID, ref, actor, actorKind string) error {
	rec, err := m.loadWorkspaceRec(ctx, tenant, ref)
	if err != nil {
		return err
	}
	// The registration is what a hold on the folder names: a hold answered active before
	// the deregistration commits keeps it (underLegalHolds).
	err = m.underLegalHolds(ctx, tenant, "folder-deregister", func(ctx context.Context) error {
		if err := m.guardRecordsDeregistration(ctx, tenant, ref, rec.String(colWsRootPath)); err != nil {
			return err
		}
		holdWindow("folder-deregister", "destroy")
		return m.Data.Mutate(folderWriteContext(ctx), tenant, func(sc store.Scope) error {
			repo, r, err := lockAdmittedFolder(ctx, sc, ref)
			if err != nil {
				return err
			}
			id, perr := model.ParseID(r.String(model.ColID))
			if perr != nil {
				return badRequest("malformed workspace id")
			}
			if aerr := appendWorkspaceAudit(ctx, sc, wsMutationInput{
				workspaceID: id, workspaceRef: ref, op: "deregister", path: r.String(colWsRootPath),
				actor: actor, actorKind: actorKind,
			}); aerr != nil {
				return aerr
			}
			return repo.Delete(ctx, id)
		})
	})
	if err == nil {
		m.rt.folderIndex.forget()
		m.terminals.closeFolder(tenant, ref, "folder_removed")
		m.sftp.Load().closeFolder(tenant, ref, "folder_removed")
		m.stopInRemovedFolder(ctx, tenant, ref)
		m.forgetFolderCommands(ctx, tenant, ref, actor, actorKind)
	}
	return err
}

// resolveWorkspace loads a workspace by ref, rejects a disabled one, and canonicalizes
// its root for the jail. It is the single resolution used by BOTH the file API and the
// launch ref→path formalization.
func (m *Module) resolveWorkspace(ctx context.Context, tenant model.TenantID, ref string) (*resolvedWorkspace, error) {
	rec, owner, err := m.loadWorkspaceRecWithOwner(ctx, tenant, ref)
	if err != nil {
		return nil, err
	}
	if reason := m.personalAllocationRefusal(tenant, rec.String(colWsRootPath), rec.String(colWsPersonalRoot), ref); reason != nil {
		return nil, reason
	}
	if rec.String(colWsState) == wsDisabled {
		return nil, conflictErr("workspace is disabled")
	}
	subpaths, err := decodeSubpaths(rec)
	if err != nil {
		return nil, err
	}
	folders, err := decodeWorkspaceReadOnlyFolders(rec)
	if err != nil {
		return nil, err
	}
	root := rec.String(colWsRootPath)
	rootReal, info, err := resolveRoot(root)
	switch {
	case errors.Is(err, errRootNotResponding):
		return nil, rootNotResponding(root)
	case errors.Is(err, fs.ErrPermission):
		if selinuxErr := selinuxFolderRefusalErr(http.StatusFailedDependency, root, root, err, false, "open", "open it again"); selinuxErr != nil {
			return nil, selinuxErr
		}
		return nil, rootNotPermitted(root)
	case rootReal == "":
		return nil, &runErr{http.StatusFailedDependency, "workspace root path is unavailable on this node"}
	case err != nil || !info.IsDir():
		return nil, &runErr{http.StatusFailedDependency, "workspace root is not a directory on this node"}
	}
	// The root is stored canonical when the folder is registered (createWorkspace). One
	// that no longer resolves to itself has a link in its path now, and what a link leads
	// to is never the folder that was registered: it is refused, wherever the link leads.
	if rootReal != filepath.Clean(root) {
		m.auditRootMoved(ctx, tenant, model.ID(rec.String(model.ColID)), ref, root)
		return nil, folderRootMoved
	}
	// The folder is held from here: the check below judges the directory held, and every
	// use reaches that directory, not whatever the name leads to by then.
	held, err := openRoot(rootReal)
	switch {
	case errors.Is(err, errRootChanged):
		return nil, folderRootChanged
	case err != nil:
		// A folder whose SELinux label keeps the engine out (one restored on a host whose policy
		// does not label its path) is named with the command that labels it.
		if selinuxErr := selinuxFolderRefusalErr(http.StatusFailedDependency, rootReal, rootReal, err, false, "open", "open it again"); selinuxErr != nil {
			return nil, selinuxErr
		}
		if errors.Is(err, fs.ErrPermission) {
			return nil, rootNotPermitted(rootReal)
		}
		return nil, &runErr{http.StatusFailedDependency, "workspace root is not a directory on this node"}
	}
	if refusal := m.folderUseRefusalCtx(ctx, tenant, rec, rootReal, held, false); refusal != nil {
		// Holding the server's data (workspace_server_data.go): kept, and never used. The
		// root judged is the stored one (above), so a person's own files are admitted only
		// for a folder that was registered there.
		_ = held.Close()
		return nil, refusal
	}
	tgt := rec.String(colWsContainerTgt)
	if tgt == "" {
		tgt = defaultContainerTarget
	}
	return &resolvedWorkspace{
		setupCommand:    rec.String(colWsSetupCommand),
		setupApproval:   storedSetupApproval(rec),
		id:              model.ID(rec.String(model.ColID)),
		ref:             ref,
		rootReal:        rootReal,
		mountMode:       rec.String(colWsMountMode),
		containerTgt:    tgt,
		dlpMode:         rec.String(colWsDLPMode),
		maxReadBytes:    workspaceMaxRead(rec),
		retentionDays:   rec.Int(colWsRetentionDays),
		allowSubpaths:   subpaths,
		readOnlyFolders: folders,
		root:            held,
		protect:         m.rt.confineProtect,
		personal:        rec.String(colWsPersonalRoot) != "",
		owner:           owner,
	}, nil
}

// folderRootMoved answers every use of, and every grant on, a folder whose stored root no
// longer resolves to itself. 409, as the other answers that need an administrator to change
// the setup. It names no path: where the link leads may be another organisation's folder.
var folderRootMoved = &runErr{http.StatusConflict, "The path this folder was registered with now passes through a link, so it no longer names the folder that was registered, and the folder is not used. Its registration and its files were kept as they are: an administrator registers the folder again at its real path and removes this registration."}

// auditRootMoved records a refused use of, or grant on, a folder whose stored root no longer
// resolves to itself, once per folder an hour (useRefusedRecordInterval). The refusal stands
// whether or not the entry could be written.
func (m *Module) auditRootMoved(ctx context.Context, tenant model.TenantID, id model.ID, ref, root string) {
	if m.Data == nil {
		return
	}
	key := tenant.String() + "/" + id.String()
	if !m.useRefused.take(key, m.now()) {
		return
	}
	err := m.sealWorkspaceMutation(ctx, tenant, wsMutationInput{
		op: "use-refused", workspaceID: id, workspaceRef: ref, path: root,
		meta: map[string]any{"reason": "root_path_crosses_a_link"},
	})
	if err != nil {
		m.useRefused.forget(key)
		m.warnf("sessions: a refused use of a folder whose registered path crosses a link was not recorded", "workspace_ref", ref, "err", redactErr(err))
	}
}

// folderRootChanged answers a use of a folder whose root was replaced while it was opened.
var folderRootChanged = &runErr{http.StatusConflict, "The folder's root was replaced while it was being opened, so it was not used. Its registration and its files were kept as they are."}

// resolveLaunchWorkspace resolves a run's workspace_ref for a program started in the folder (a
// terminal, a session's tool, a companion, SFTP, the console's Git, worktree cleanup, document
// expansion): an empty ref means no registered workspace. A non-empty ref MUST resolve to a
// registered, active, tenant-owned workspace — otherwise the launch is DENIED (deny-closed).
// While a legal hold covers the folder, or a registered folder inside, around or aliasing it
// (folderUnderHold), the folder is read-only to the program (ws.underHold = true, ws.mountMode =
// mountRO). While one covers the repository the folder is a linked worktree of, that repository's
// Git directories are (ws.gitUnderHold). A hold that cannot be read refuses the start (503
// legal_hold_unavailable), as a file edit is refused.
func (m *Module) resolveLaunchWorkspace(ctx context.Context, tenant model.TenantID, ref string) (*resolvedWorkspace, error) {
	if strings.TrimSpace(ref) == "" {
		return nil, nil
	}
	ws, err := m.resolveWorkspace(ctx, tenant, ref)
	if err != nil {
		var re *runErr
		if errors.As(err, &re) && re.status == http.StatusNotFound {
			return nil, errFolderRefUnknown
		}
		return nil, err
	}
	if err := ws.holdFolder(); err != nil {
		ws.close()
		return nil, folderRootChanged
	}
	if len(ws.readOnlyFolders) > 0 {
		registered, err := m.registeredFolders(tenant, true)
		if err != nil {
			ws.close()
			m.warnf("sessions: cannot read the registered folders to check read_only_folders at launch; the folder is not used", "tenant", tenant.String(), "err", redactErr(err))
			return nil, errFolderIndexUnread
		}
		personalRoot := ""
		if ws.personal {
			personalRoot = ws.rootReal
		}
		for _, path := range ws.readOnlyFolders {
			file, err := confine.OpenDirectory(path)
			if err != nil {
				ws.close()
				return nil, &runErr{http.StatusFailedDependency, "The read-only folder " + path + " is unavailable or has changed on this server."}
			}
			ws.readOnlyHandles = append(ws.readOnlyHandles, file)
			if refusal := m.readOnlyFolderUseRefusal(ctx, tenant, ws.id, ws.owner, personalRoot, registered, path); refusal != nil {
				ws.close()
				return nil, refusal
			}
		}
	}
	held, err := m.folderUnderHold(ctx, tenant, ws)
	if err != nil {
		ws.close()
		return nil, err
	}
	if held {
		ws.underHold, ws.mountMode = true, mountRO
	}
	for _, path := range ws.readOnlyFolders {
		roHeld, err := m.PathUnderLegalHold(ctx, tenant, path)
		if err != nil {
			ws.close()
			return nil, err
		}
		if roHeld {
			ws.heldReadOnlyFolders = appendUniquePath(ws.heldReadOnlyFolders, resolvedPath(path))
		}
	}
	if err := m.judgeGit(ctx, tenant, ws); err != nil {
		ws.close()
		return nil, err
	}
	return ws, nil
}

// close releases what the resolution holds: the folder's root and its read-only folders.
func (ws *resolvedWorkspace) close() {
	if ws == nil {
		return
	}
	if ws.root != nil {
		_ = ws.root.Close()
		ws.root = nil
	}
	if ws.folder != nil {
		_ = ws.folder.Close()
		ws.folder = nil
	}
	ws.closeReadOnlyHandles()
}

// holdFolder opens the folder's root as a launch handle, with no link in any of its names,
// and keeps it only when it is the directory the resolution holds. Off Linux nothing is
// confined, so there is nothing to hand a launch.
func (ws *resolvedWorkspace) holdFolder() error {
	if !fileScopeSupported || ws.root == nil {
		return nil
	}
	dir, err := confine.OpenDirectory(ws.rootReal)
	if err != nil {
		return err
	}
	held, herr := ws.root.Stat(".")
	opened, oerr := dir.Stat()
	if herr != nil || oerr != nil || !os.SameFile(held, opened) {
		_ = dir.Close()
		return errRootChanged
	}
	ws.folder = dir
	return nil
}

// name is abs, a path the jail admitted, as a name below the held root ("." for the root).
func (ws *resolvedWorkspace) name(abs string) (string, error) {
	if ws.root == nil || !within(ws.rootReal, abs) {
		return "", errTraversal
	}
	return filepath.Rel(ws.rootReal, abs)
}

// noDeleteIsolationRefusal is why a write-without-delete folder cannot serve a
// session: the rule is a native Landlock grant, and a container or sandbox mount would
// be plain read-write. Deny closed, never a promise nothing enforces.
func (ws *resolvedWorkspace) noDeleteIsolationRefusal(isolation Isolation) error {
	if ws == nil || ws.mountMode != mountNoDelete || isolation == IsolationNative || isolation == "" {
		return nil
	}
	return &runErr{http.StatusUnprocessableEntity, "a write-without-delete folder is enforced for native sessions only (isolation=native)"}
}

func (ws *resolvedWorkspace) closeReadOnlyHandles() {
	if ws != nil {
		for _, file := range ws.readOnlyHandles {
			_ = file.Close()
		}
	}
}

// jail resolves rel within the workspace and enforces the allow-subpath policy.
func (ws *resolvedWorkspace) jail(rel string, mustExist bool) (string, error) {
	abs, err := resolveBeneath(ws.rootReal, rel, mustExist)
	if err != nil {
		return "", err
	}
	if !underAllowedSubpath(ws.rootReal, ws.allowSubpaths, abs) {
		return "", errTraversal
	}
	return abs, nil
}

// jailEntry is jail for a request that acts on the entry rel names. The entry's directory is
// resolved and held; the entry's own name is taken as given and never followed, so the entry
// may be a link that leads nowhere or out of the folder: the request touches the link alone.
// The allow-subpath policy is judged where the entry is, not where it leads. With mustExist
// an entry that is not there is errFileNotExist; without it (the destination of a move) the
// entry need not exist, and when its directory does not either, the entry comes back judged
// and with no directory (dir is nil). The folder itself has no base. The caller closes the
// entry.
func (ws *resolvedWorkspace) jailEntry(rel string, mustExist bool) (*namedEntry, error) {
	dirAbs, base, err := resolveEntryBeneath(ws.rootReal, rel, mustExist)
	if err != nil {
		return nil, err
	}
	abs := filepath.Join(dirAbs, base)
	if !underAllowedSubpath(ws.rootReal, ws.allowSubpaths, abs) {
		return nil, errTraversal
	}
	name, err := ws.name(abs)
	if err != nil {
		return nil, err
	}
	if base == "" {
		return &namedEntry{dirAbs: dirAbs, abs: abs, name: name}, nil
	}
	e, err := ws.entryBelow(name)
	if e != nil && errors.Is(err, errTraversal) {
		if _, serr := ws.root.Stat(filepath.Dir(name)); errors.Is(serr, fs.ErrNotExist) {
			err = nil // below a link that leads nowhere: there is no directory
		}
	}
	if err != nil {
		return nil, err
	}
	if mustExist {
		err := e.look()
		if err == nil && !e.exists {
			err = errFileNotExist
		}
		if err != nil {
			e.close()
			return nil, err
		}
	}
	return e, nil
}

// entryBelow is the entry at name, a path below the folder with every link resolved. Its
// directory is reached from the held root one name at a time, following no link. Where a name
// of it is missing the entry has none (dir is nil); where one is a file or a link it has none
// either, and the error is errTraversal.
func (ws *resolvedWorkspace) entryBelow(name string) (*namedEntry, error) {
	if ws.root == nil || !filepath.IsLocal(name) || filepath.Clean(name) == "." {
		return nil, errTraversal
	}
	dir, _, err := openDirBelow(ws.root, filepath.Dir(name), false)
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	abs := filepath.Join(ws.rootReal, name)
	return &namedEntry{root: ws.root, dir: dir, dirAbs: filepath.Dir(abs), base: filepath.Base(name), abs: abs, name: filepath.Clean(name),
		noRename: ws.mountMode == mountNoDelete || !underAllowedSubpath(ws.rootReal, ws.allowSubpaths, filepath.Join(filepath.Dir(abs), asideName()))}, err
}

// listFiles lists one directory level under the workspace, paginated by name.
func (m *Module) listFiles(ctx context.Context, tenant model.TenantID, ref, rel string, limit int, cursor, actor, actorKind string) (fileListResponse, error) {
	ws, err := m.resolveWorkspace(ctx, tenant, ref)
	if err != nil {
		return fileListResponse{}, err
	}
	defer ws.close()
	abs, err := ws.jail(rel, true)
	if err != nil {
		return fileListResponse{}, mapFSErr(err)
	}
	name, err := ws.name(abs)
	if err != nil {
		return fileListResponse{}, mapFSErr(err)
	}
	info, err := ws.root.Stat(name)
	if err != nil {
		return fileListResponse{}, mapFSErr(err)
	}
	if !info.IsDir() {
		return fileListResponse{}, badRequest("path is not a directory")
	}
	all, err := listDir(ws.root, name)
	if err != nil {
		return fileListResponse{}, mapFSErr(err)
	}
	page, next, more := pageByName(all, cursor, limit)
	m.auditWorkspaceRead(ctx, tenant, wsMutationInput{op: "list", workspaceID: ws.id, workspaceRef: ref, path: normRel(rel), actor: actor, actorKind: actorKind})
	return fileListResponse{Path: normRel(rel), Entries: page, Cursor: next, HasMore: more}, nil
}

// statFile returns metadata for one entry.
func (m *Module) statFile(ctx context.Context, tenant model.TenantID, ref, rel, actor, actorKind string) (fileEntry, error) {
	ws, err := m.resolveWorkspace(ctx, tenant, ref)
	if err != nil {
		return fileEntry{}, err
	}
	defer ws.close()
	abs, err := ws.jail(rel, true)
	if err != nil {
		return fileEntry{}, mapFSErr(err)
	}
	relPath, err := ws.name(abs)
	if err != nil {
		return fileEntry{}, mapFSErr(err)
	}
	info, err := ws.root.Lstat(relPath)
	if err != nil {
		return fileEntry{}, mapFSErr(err)
	}
	m.auditWorkspaceRead(ctx, tenant, wsMutationInput{op: "stat", workspaceID: ws.id, workspaceRef: ref, path: normRel(rel), actor: actor, actorKind: actorKind})
	return entryFromInfo(filepath.Base(abs), filepath.ToSlash(relPath), info), nil
}

// readFile reads a file's content (size-bounded), applies the workspace's DLP posture,
// and audits the read with the detected classes (never the content).
func (m *Module) readFile(ctx context.Context, tenant model.TenantID, ref, rel, actor, actorKind string) (fileReadResponse, error) {
	ws, err := m.resolveWorkspace(ctx, tenant, ref)
	if err != nil {
		return fileReadResponse{}, err
	}
	defer ws.close()
	abs, err := ws.jail(rel, true)
	if err != nil {
		return fileReadResponse{}, mapFSErr(err)
	}
	f, info, err := ws.openRegularForRead(abs)
	if err != nil {
		return fileReadResponse{}, err
	}
	defer func() { _ = f.Close() }()
	limit := ws.maxReadBytes
	data := make([]byte, 0, min64(info.Size(), limit)+1)
	buf := make([]byte, 32*1024)
	truncated := false
	for int64(len(data)) <= limit {
		n, rerr := f.Read(buf)
		if n > 0 {
			data = append(data, buf[:n]...)
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return fileReadResponse{}, mapFSErr(rerr)
		}
	}
	if int64(len(data)) > limit {
		data = data[:limit]
		truncated = true
	}
	resp, err := m.answerRead(ctx, tenant, ws, rel, "read", data, info.Size(), truncated, actor, actorKind)
	if err == nil {
		resp.ETag = m.rawWrites.version(info.Size(), info.ModTime(), resp.SHA256)
	}
	return resp, err
}

// readFileAtHead is readFile for the content git HEAD holds for the file, so a client can
// show what differs before anything is published. It is the same governed read: the
// workspace's path policy, its size limit and its DLP posture apply to the committed
// text, and the read is audited. The file need not exist in the working tree any more.
// Nothing is executed in the folder (git_head.go). A workspace with no readable history,
// or a file HEAD does not have, is a 404.
func (m *Module) readFileAtHead(ctx context.Context, tenant model.TenantID, ref, rel, actor, actorKind string) (fileReadResponse, error) {
	ws, err := m.resolveWorkspace(ctx, tenant, ref)
	if err != nil {
		return fileReadResponse{}, err
	}
	defer ws.close()
	if _, err := ws.jail(rel, false); err != nil {
		return fileReadResponse{}, mapFSErr(err)
	}
	// The jail judged the path as the working tree resolves it; HEAD is looked up by the
	// path as written, and a link the agent made could map one onto the other.
	if !underAllowedSubpath(ws.rootReal, ws.allowSubpaths, filepath.Join(ws.rootReal, filepath.FromSlash(normRel(rel)))) {
		return fileReadResponse{}, mapFSErr(errTraversal)
	}
	data, err := headBlob(ws.root, normRel(rel))
	switch {
	case errors.Is(err, fs.ErrInvalid):
		return fileReadResponse{}, badRequest("path must name a file")
	case errors.Is(err, errNoRepository), errors.Is(err, errNotInHead):
		return fileReadResponse{}, &runErr{http.StatusNotFound, err.Error()}
	case errors.Is(err, errHeadTooLarge):
		return fileReadResponse{}, &runErr{http.StatusRequestEntityTooLarge, err.Error()}
	case err != nil:
		return fileReadResponse{}, mapFSErr(err)
	}
	size, truncated := int64(len(data)), false
	if size > ws.maxReadBytes {
		data, truncated = data[:ws.maxReadBytes], true
	}
	return m.answerRead(ctx, tenant, ws, rel, "read-head", data, size, truncated, actor, actorKind)
}

// answerRead ends every governed read of a workspace file: the DLP posture over the bytes,
// the audit of the read with the classes found (never the content), and the response.
// op is the audited operation; a denial is op+"-denied".
func (m *Module) answerRead(ctx context.Context, tenant model.TenantID, ws *resolvedWorkspace, rel, op string, data []byte, size int64, truncated bool, actor, actorKind string) (fileReadResponse, error) {
	hits, deny := m.classifyContent(ctx, ws.dlpMode, data)
	classes := dlpClasses(hits)
	if deny {
		m.auditWorkspaceRead(ctx, tenant, wsMutationInput{op: op + "-denied", workspaceID: ws.id, workspaceRef: ws.ref, path: normRel(rel), actor: actor, actorKind: actorKind, classes: classes})
		return fileReadResponse{}, forbiddenErr("read denied by workspace DLP policy" + classSuffix(classes))
	}
	resp := fileReadResponse{Path: normRel(rel), Size: size, Truncated: truncated, Sensitivity: hits, SHA256: sha256Hex(data)}
	if utf8.Valid(data) {
		resp.Encoding, resp.Content = "utf-8", string(data)
	} else {
		resp.Encoding, resp.Content = "base64", base64.StdEncoding.EncodeToString(data)
	}
	m.auditWorkspaceRead(ctx, tenant, wsMutationInput{op: op, workspaceID: ws.id, workspaceRef: ws.ref, path: normRel(rel), actor: actor, actorKind: actorKind, classes: classes})
	return resp, nil
}

// writeFile creates/overwrites a file. The write is anchored by content hash in the
// audit chain BEFORE the filesystem op (deny-closed: no unaudited mutation).
func (m *Module) writeFile(ctx context.Context, tenant model.TenantID, ref, rel string, content []byte, actor, actorKind string) (writeResponse, error) {
	return m.writeFileIf(ctx, tenant, ref, rel, content, actor, actorKind, nil)
}

// writeFileIf is writeFile under the raw write's precondition (workspace_precondition.go).
func (m *Module) writeFileIf(ctx context.Context, tenant model.TenantID, ref, rel string, content []byte, actor, actorKind string, cond *writeCondition) (writeResponse, error) {
	return m.writeWorkspaceFile(ctx, tenant, ref, rel, content, actor, actorKind, false, cond)
}

// Binary uploads from My files request conversion. Text edits retain the
// published raw-write behavior, including creating empty JSON or HTML files.
func (m *Module) writeDocumentFile(ctx context.Context, tenant model.TenantID, ref, rel string, content []byte, actor, actorKind string, cond *writeCondition) (writeResponse, error) {
	if !m.supportsDocument(rel) {
		return m.writeWorkspaceFile(ctx, tenant, ref, rel, content, actor, actorKind, false, cond)
	}
	// Resolve and authorize before giving bytes to a child.
	ws, err := m.resolveWorkspace(ctx, tenant, ref)
	if err != nil {
		return writeResponse{}, err
	}
	defer ws.close()
	if ws.mountMode == mountRO {
		return writeResponse{}, forbiddenErr("workspace is read-only")
	}
	abs, err := ws.jail(rel, false)
	if err != nil {
		return writeResponse{}, mapFSErr(err)
	}
	if err := ws.refuseGitPath(rel, abs); err != nil {
		return writeResponse{}, err
	}
	md, err := m.documentMarkdown(ctx, rel, content)
	if err != nil {
		return writeResponse{}, badRequest(err.Error())
	}
	// Both files must fit, and the document is written first: a copy that cannot be written is
	// refused before the document lands, so a refused upload leaves nothing behind.
	if int64(len(md)) > ws.maxReadBytes {
		return writeResponse{}, badRequest("the document's Markdown copy exceeds the workspace size limit")
	}
	result, err := m.writeWorkspaceFile(ctx, tenant, ref, rel, content, actor, actorKind, false, cond)
	if err != nil {
		return writeResponse{}, err
	}
	_, err = m.writeWorkspaceFile(ctx, tenant, ref, rel+"."+rand.Text()+".md", md, actor, actorKind, true, nil)
	return result, err
}

func (m *Module) writeWorkspaceFile(ctx context.Context, tenant model.TenantID, ref, rel string, content []byte, actor, actorKind string, exclusive bool, cond *writeCondition) (writeResponse, error) {
	ws, err := m.resolveWorkspace(ctx, tenant, ref)
	if err != nil {
		return writeResponse{}, err
	}
	defer ws.close()
	if ws.mountMode == mountRO {
		return writeResponse{}, forbiddenErr("workspace is read-only")
	}
	if int64(len(content)) > ws.maxReadBytes {
		return writeResponse{}, badRequest("content exceeds the workspace size limit")
	}
	abs, err := ws.jail(rel, false)
	if err != nil {
		return writeResponse{}, mapFSErr(err)
	}
	if abs == ws.rootReal {
		return writeResponse{}, badRequest("cannot write the workspace root itself")
	}
	if err := ws.refuseGitPath(rel, abs); err != nil {
		return writeResponse{}, err
	}
	name, err := ws.name(abs)
	if err != nil {
		return writeResponse{}, mapFSErr(err)
	}
	var entry *namedEntry
	if exclusive && cond == nil {
		entry, err = ws.jailEntry(rel, false) // the wiki's path as written, never through a link at its name
	} else {
		entry, err = ws.entryBelow(name)
	}
	if err != nil {
		return writeResponse{}, mapFSErr(err)
	}
	defer entry.close()
	// Before any lock: a slow pass over the content delays nobody's hold.
	hash := sha256Hex(content)
	// The write is labeled like a read of the same bytes. The deny posture guards reads: the
	// published write contract stays open, so the verdict is dropped and only the labels stay.
	hits, _ := m.classifyContent(ctx, ws.dlpMode, content)
	out := writeResponse{Path: normRel(rel), Size: int64(len(content)), SHA256: hash, Sensitivity: hits}
	onlyNew := exclusive || cond != nil && cond.createOnly
	write := func(ctx context.Context) error {
		if cond != nil {
			if err := cond.check(&m.rawWrites, entry, ws.maxReadBytes, int64(len(content))); err != nil {
				return err
			}
		}
		if _, err := entry.again(); err != nil {
			return mapFSErr(err)
		}
		if serr := m.sealWorkspaceMutation(ctx, tenant, wsMutationInput{
			workspaceID: ws.id, workspaceRef: ref, folder: ws.rootReal, op: "write", path: normRel(rel), contentHash: hash,
			actor: actor, actorKind: actorKind, classes: dlpClasses(hits), paths: activityPaths(normRel(rel), name),
		}); serr != nil {
			return &runErr{http.StatusServiceUnavailable, "could not record the write (denied)"}
		}
		err := m.whileTaken(ctx, tenant, ws, []*namedEntry{entry}, func() error {
			out.Created = !entry.exists
			err := entry.write(content, onlyNew)
			if onlyNew && nameTaken(err) {
				return &versionErr{http.StatusConflict, msgNameExists, ""}
			}
			return err
		})
		if err != nil {
			return mapFSErr(err)
		}
		if cond != nil && entry.look() == nil {
			out.ETag = m.rawWrites.version(entry.st.Size, statMtime(&entry.st), hash)
		}
		return nil
	}
	if exclusive {
		// Creating a new file destroys nothing, so nothing is asked.
		if err := entry.look(); err != nil {
			return writeResponse{}, mapFSErr(err)
		}
		if !entry.exists {
			err := write(ctx)
			if !errors.As(err, new(*versionErr)) {
				return out, err
			}
			_ = entry.look()
		}
		// The name is taken: its file stays.
		if !entry.isRegular() {
			return writeResponse{}, conflictErr("wiki path changed")
		}
		return writeResponse{Path: normRel(rel), Created: false}, nil
	}
	if err := m.onEntries(ctx, tenant, "folder-write", ws, nil, []*namedEntry{entry}, write); err != nil {
		return writeResponse{}, err
	}
	return out, nil
}

// mkdir creates a directory (and parents) under the workspace.
func (m *Module) mkdir(ctx context.Context, tenant model.TenantID, ref, rel, actor, actorKind string) (fileEntry, error) {
	ws, err := m.resolveWorkspace(ctx, tenant, ref)
	if err != nil {
		return fileEntry{}, err
	}
	defer ws.close()
	if ws.mountMode == mountRO {
		return fileEntry{}, forbiddenErr("workspace is read-only")
	}
	abs, err := ws.jail(rel, false)
	if err != nil {
		return fileEntry{}, mapFSErr(err)
	}
	if abs == ws.rootReal {
		return fileEntry{}, badRequest("cannot mkdir the workspace root itself")
	}
	if err := ws.refuseGitPath(rel, abs); err != nil {
		return fileEntry{}, err
	}
	relPath, err := ws.name(abs)
	if err != nil {
		return fileEntry{}, mapFSErr(err)
	}
	if serr := m.sealWorkspaceMutation(ctx, tenant, wsMutationInput{
		workspaceID: ws.id, workspaceRef: ref, folder: ws.rootReal, op: "mkdir", path: normRel(rel), actor: actor, actorKind: actorKind,
		paths: activityPaths(normRel(rel), relPath),
	}); serr != nil {
		return fileEntry{}, &runErr{http.StatusServiceUnavailable, "could not record the mkdir (denied)"}
	}
	if err := ws.root.MkdirAll(relPath, 0o755); err != nil {
		return fileEntry{}, mapFSErr(err)
	}
	info, err := ws.root.Lstat(relPath)
	if err != nil {
		return fileEntry{}, mapFSErr(err)
	}
	return entryFromInfo(filepath.Base(abs), filepath.ToSlash(relPath), info), nil
}

// moveFile renames/moves an entry within the workspace (both ends jailed). The entry named
// is what moves: a link moves as a link, and a link at the destination is replaced, never
// written through, as rename(2) does. cond says what may be replaced (moveTargetCheck).
func (m *Module) moveFile(ctx context.Context, tenant model.TenantID, ref, from, to string, cond *writeCondition, actor, actorKind string) error {
	ws, err := m.resolveWorkspace(ctx, tenant, ref)
	if err != nil {
		return err
	}
	defer ws.close()
	if ws.mountMode == mountRO {
		return forbiddenErr("workspace is read-only")
	}
	if ws.mountMode == mountNoDelete {
		return forbiddenErr("workspace does not allow moving or renaming files")
	}
	src, err := ws.jailEntry(from, true)
	if err != nil {
		return mapFSErr(err)
	}
	defer src.close()
	dst, err := ws.jailEntry(to, false)
	if err != nil {
		return mapFSErr(err)
	}
	defer dst.close()
	if src.base == "" || dst.base == "" {
		return badRequest("cannot move the workspace root itself")
	}
	if src.isDir() && within(src.abs, dst.dirAbs) {
		return badRequest("cannot move a folder into itself")
	}
	if err := ws.refuseGitEntry(from, src); err != nil {
		return err
	}
	if err := ws.refuseGitEntry(to, dst); err != nil {
		return err
	}
	// Both ends are judged: what moves leaves the place that keeps it, and what it replaces goes.
	ends := []*namedEntry{src, dst}
	return m.onEntries(ctx, tenant, "folder-move", ws, nil, ends, func(ctx context.Context) error {
		if src.abs == dst.abs {
			cond = nil // the entry itself stands there
		}
		if err := m.rawWrites.moveTargetCheck(dst, cond, ws.maxReadBytes); err != nil {
			return err
		}
		if err := src.unchanged(); err != nil {
			return mapFSErr(err)
		}
		if _, err := dst.again(); err != nil {
			return mapFSErr(err) // the destination's directory does not exist
		}
		if serr := m.sealWorkspaceMutation(ctx, tenant, wsMutationInput{
			workspaceID: ws.id, workspaceRef: ref, folder: ws.rootReal, op: "move", path: normRel(from), path2: normRel(to),
			actor: actor, actorKind: actorKind, paths: activityPaths(normRel(from), src.name, normRel(to), dst.name),
		}); serr != nil {
			return &runErr{http.StatusServiceUnavailable, "could not record the move (denied)"}
		}
		err := m.whileTaken(ctx, tenant, ws, ends, func() error {
			if cond != nil && cond.createOnly && dst.exists { // taken since the check
				return m.rawWrites.moveTargetCheck(dst, cond, ws.maxReadBytes)
			}
			return moveEntry(src, dst)
		})
		if errors.Is(err, syscall.EINVAL) {
			return badRequest("cannot move a folder into itself")
		}
		return mapFSErr(err)
	})
}

// deleteFile removes the entry rel names: a file, a link (the link alone, whatever it leads
// to) or, with recursive, a directory subtree. The workspace root itself is never deletable.
func (m *Module) deleteFile(ctx context.Context, tenant model.TenantID, ref, rel string, recursive bool, actor, actorKind string) error {
	ws, err := m.resolveWorkspace(ctx, tenant, ref)
	if err != nil {
		return err
	}
	defer ws.close()
	if ws.mountMode == mountRO {
		return forbiddenErr("workspace is read-only")
	}
	if ws.mountMode == mountNoDelete {
		return forbiddenErr("workspace does not allow deleting files")
	}
	entry, err := ws.jailEntry(rel, true)
	if err != nil {
		return mapFSErr(err)
	}
	defer entry.close()
	if entry.base == "" {
		return badRequest("cannot delete the workspace root itself")
	}
	if err := ws.refuseGitEntry(rel, entry); err != nil {
		return err
	}
	return m.onEntries(ctx, tenant, "folder-delete", ws, nil, []*namedEntry{entry}, func(ctx context.Context) error {
		if err := entry.unchanged(); err != nil {
			return mapFSErr(err)
		}
		op := "delete"
		if recursive {
			op = "delete-recursive"
		}
		if serr := m.sealWorkspaceMutation(ctx, tenant, wsMutationInput{
			workspaceID: ws.id, workspaceRef: ref, folder: ws.rootReal, op: op, path: normRel(rel), actor: actor, actorKind: actorKind,
			paths: activityPaths(normRel(rel), entry.name),
		}); serr != nil {
			return &runErr{http.StatusServiceUnavailable, "could not record the delete (denied)"}
		}
		return mapFSErr(entry.remove(recursive))
	})
}

// loadWorkspaceRec reads the workspace row by ref (typed not-found).
func (m *Module) loadWorkspaceRec(ctx context.Context, tenant model.TenantID, ref string) (model.Record, error) {
	rec, _, err := m.loadWorkspaceRecWithOwner(ctx, tenant, ref)
	return rec, err
}

// loadWorkspaceRecWithOwner reads the workspace row and its Resource.Owner in one read.
func (m *Module) loadWorkspaceRecWithOwner(ctx context.Context, tenant model.TenantID, ref string) (model.Record, string, error) {
	if strings.TrimSpace(ref) == "" {
		return nil, "", badRequest("workspace ref required")
	}
	var rec model.Record
	var owner string
	err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(workspaceKind)
		if err != nil {
			return err
		}
		r, err := findWorkspaceRec(ctx, repo, ref)
		if err != nil {
			return err
		}
		rec = r
		if res, rerr := sc.Resources().Get(ctx, model.ID(r.String(model.ColID))); rerr == nil {
			owner = res.Owner
		}
		return nil
	})
	return rec, owner, err
}

// findWorkspaceRec lists a workspace by its unique ref (typed not-found).
func findWorkspaceRec(ctx context.Context, repo store.GenericRepo, ref string) (model.Record, error) {
	recs, _, err := repo.List(ctx, model.Query{Filters: []model.Filter{eq(colWsRef, ref)}, Limit: 1})
	if err != nil {
		return nil, err
	}
	if len(recs) == 0 {
		return nil, errWorkspaceNotFound
	}
	return recs[0], nil
}

// lockWorkspaceRec reads the folder row by ref under its row lock. Update writes
// the whole record, so every read-modify-write of this row takes the lock first;
// a concurrent writer then waits and applies on top instead of being refused.
func lockWorkspaceRec(ctx context.Context, repo store.GenericRepo, ref string) (model.Record, error) {
	rec, err := findWorkspaceRec(ctx, repo, ref)
	if err != nil {
		return nil, err
	}
	locker, ok := repo.(store.RowLocker[model.Record])
	if !ok {
		return nil, &runErr{http.StatusServiceUnavailable, "workspace registry cannot lock the folder record"}
	}
	return locker.Lock(ctx, model.ID(rec.String(model.ColID)))
}

// admittedFolder is the folder that a route's own check admitted its caller to change, as it
// was when the check read it.
type admittedFolder struct {
	id         model.ID
	owner      string
	department model.ID
	// engine: the folder is the caller's own and the caller is confined to a department. Their
	// view of the registry is read-only (store.ConfinedReads), so the admitted write goes with
	// the engine's authority, as the registration of their «My files» does.
	engine bool
}

type admittedFolderKey struct{}

// withAdmittedFolder marks ctx with the folder that mc's caller was just admitted to change.
// Only the writer of that one record reads the mark (folderWriteContext, lockAdmittedFolder):
// everything else the caller reads or writes keeps their confinement.
func withAdmittedFolder(ctx context.Context, mc api.ModuleContext, id model.ID, owner string, department model.ID) context.Context {
	f := admittedFolder{id: id, owner: owner, department: department}
	if _, confined := mc.Principal.ConfinedWorkspaceIn(mc.Tenant); confined {
		f.engine = owner != "" && owner == personalFolderOwner(mc.Principal)
	}
	return context.WithValue(ctx, admittedFolderKey{}, f)
}

// folderWriteContext is the context that the write of the admitted folder's record runs with.
func folderWriteContext(ctx context.Context) context.Context {
	if f, ok := ctx.Value(admittedFolderKey{}).(admittedFolder); ok && f.engine {
		return api.EngineAuthority(ctx)
	}
	return ctx
}

// lockAdmittedFolder is lockWorkspaceRec for a writer behind a route's check. Under the row's
// lock the folder must still be the one that was admitted, of the same person and department;
// one that changed hands meanwhile is not the caller's to change.
func lockAdmittedFolder(ctx context.Context, sc store.Scope, ref string) (store.GenericRepo, model.Record, error) {
	repo, err := sc.Ext(workspaceKind)
	if err != nil {
		return nil, nil, err
	}
	rec, err := lockWorkspaceRec(ctx, repo, ref)
	if err != nil {
		return nil, nil, err
	}
	f, ok := ctx.Value(admittedFolderKey{}).(admittedFolder)
	if !ok {
		return repo, rec, nil
	}
	res, err := sc.Resources().Get(ctx, recordID(rec))
	if err != nil {
		return nil, nil, err
	}
	if res.ID != f.id || res.Owner != f.owner || res.WorkspaceID != f.department {
		return nil, nil, errWorkspaceNotFound
	}
	return repo, rec, nil
}

// validateWorkspace normalizes and validates a registration.
func validateWorkspace(p *CreateWorkspaceParams) error {
	p.RootPath = strings.TrimSpace(p.RootPath)
	if p.RootPath == "" {
		return badRequest("root_path required")
	}
	if !filepath.IsAbs(p.RootPath) {
		return badRequest("root_path must be absolute")
	}
	if p.MountMode == "" {
		p.MountMode = mountRW
	}
	if p.MountMode != mountRW && p.MountMode != mountRO && p.MountMode != mountNoDelete {
		return badRequest("invalid mount_mode (want rw|ro|write_no_delete)")
	}
	dlpMode, err := normalizeDLPMode(p.DLPMode)
	if err != nil {
		return err
	}
	p.DLPMode = dlpMode
	p.ContainerTarget = strings.TrimSpace(p.ContainerTarget)
	if p.ContainerTarget == "" {
		p.ContainerTarget = defaultContainerTarget
	}
	if !filepath.IsAbs(p.ContainerTarget) {
		return badRequest("container_target must be absolute")
	}
	p.Name = strings.TrimSpace(p.Name)
	if p.MaxReadBytes < 0 {
		return badRequest("max_read_bytes must be non-negative")
	}
	p.AllowSubpaths, err = normalizeWorkspaceSubpaths(p.AllowSubpaths)
	return err
}

// normalizeDLPMode is the one validation of a workspace's DLP mode, shared by
// registration and PATCH: empty selects off.
func normalizeDLPMode(mode string) (string, error) {
	switch mode {
	case "":
		return dlpOff, nil
	case dlpLabel, dlpDeny, dlpOff:
		return mode, nil
	}
	return "", badRequest("invalid dlp_mode (want label|deny|off)")
}

// normalizeWorkspaceSubpaths applies only to registration input. Stored entries
// already carry authority and must never be trimmed or omitted during a read.
func normalizeWorkspaceSubpaths(subpaths []string) ([]string, error) {
	clean := subpaths[:0]
	for _, s := range subpaths {
		s = strings.TrimSpace(s)
		if err := validateWorkspaceSubpath(s); err != nil {
			return nil, err
		}
		if s != "" {
			clean = append(clean, s)
		}
	}
	return clean, nil
}

// validateWorkspaceSubpath checks meaning without rewriting the path. An exact
// empty string is a supported legacy root entry, not a missing policy element.
func validateWorkspaceSubpath(s string) error {
	if strings.IndexByte(s, 0) >= 0 || filepath.IsAbs(s) {
		return badRequest("allow_subpaths entries must be relative, NUL-free")
	}
	c := filepath.Clean(filepath.FromSlash(s))
	if c == ".." || strings.HasPrefix(c, ".."+string(filepath.Separator)) {
		return badRequest("allow_subpaths entries must stay within the workspace (no ..)")
	}
	return nil
}

// --- small helpers ----------------------------------------------------------------

// pageByName returns one page of entries with name > cursor (entries are pre-sorted by
// name), the next cursor, and whether more remain.
func pageByName(all []fileEntry, cursor string, limit int) ([]fileEntry, string, bool) {
	if limit <= 0 {
		limit = defaultListPage
	}
	if limit > maxListPage {
		limit = maxListPage
	}
	start := 0
	if cursor != "" {
		start = sort.Search(len(all), func(i int) bool { return all[i].Name > cursor })
	}
	end := start + limit
	more := end < len(all)
	if end > len(all) {
		end = len(all)
	}
	page := all[start:end]
	next := ""
	if more && len(page) > 0 {
		next = page[len(page)-1].Name
	}
	return page, next, more
}

// mapFSErr maps a filesystem/jail error to a typed runErr (HTTP status).
func mapFSErr(err error) error {
	var pathErr *fs.PathError
	switch {
	case err == nil:
		return nil
	case errors.As(err, new(*runErr)), errors.As(err, new(*versionErr)):
		return err // already an answer
	// os.Root does not export its escape error.
	case errors.Is(err, errTraversal), errors.As(err, &pathErr) && pathErr.Err.Error() == "path escapes from parent":
		return forbiddenErr("path traversal denied")
	case errors.Is(err, errFileNotExist), errors.Is(err, fs.ErrNotExist):
		return &runErr{http.StatusNotFound, "path not found"}
	case errors.Is(err, fs.ErrPermission):
		return forbiddenErr("filesystem permission denied")
	case errors.Is(err, fs.ErrExist):
		return conflictErr("path already exists")
	default:
		return refusalWithCause(&runErr{http.StatusInternalServerError, "filesystem error"}, err)
	}
}

// normRel returns the cleaned, slash-form workspace-relative path for display/audit
// ("" → "."). The name is the one the jail took (cleanRel): nothing is trimmed, so a record
// names the entry that was acted on.
func normRel(rel string) string {
	c := filepath.ToSlash(filepath.Clean("/" + rel))
	c = strings.TrimPrefix(c, "/")
	if c == "" {
		return "."
	}
	return c
}

// activityPaths returns unique non-empty slash-separated relative paths for folder_activity.
// Recording both the caller's path and the jail-resolved path ensures writes through internal
// symlinks match Git-tracked paths.
func activityPaths(paths ...string) []string {
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		if p == "" {
			continue
		}
		p = filepath.ToSlash(filepath.Clean(filepath.FromSlash(p)))
		if p == "." || slices.Contains(out, p) {
			continue
		}
		out = append(out, p)
	}
	return out
}

// classSuffix renders the DLP classes for an error message (no values).
func classSuffix(classes []string) string {
	if len(classes) == 0 {
		return ""
	}
	return " (classes: " + strings.Join(classes, ",") + ")"
}

func min64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

// encodeSubpaths marshals the allowlist to JSON text for the KindJSON column.
func encodeSubpaths(subs []string) (string, error) {
	clean := subs[:0]
	for _, s := range subs {
		if s = strings.TrimSpace(s); s != "" {
			clean = append(clean, s)
		}
	}
	if len(clean) == 0 {
		return "", nil
	}
	b, err := json.Marshal(clean)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// decodeSubpaths preserves SQL NULL, empty text, JSON null and [] as unrestricted.
// Any other unreadable policy is unavailable, never an unrestricted workspace.
func decodeSubpaths(rec model.Record) ([]string, error) {
	if rec.IsNull(colWsAllowSubpaths) {
		return nil, nil
	}
	unavailable := func() error {
		return &runErr{http.StatusFailedDependency, "workspace allow_subpaths policy is unavailable"}
	}
	raw, ok := rec[colWsAllowSubpaths].(string)
	if !ok {
		return nil, unavailable()
	}
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	// A null array member is not a path. Decoding directly into []string would
	// silently turn it into "", which is the root under the subpath policy.
	var values []*string
	if err := json.Unmarshal([]byte(raw), &values); err != nil {
		return nil, unavailable()
	}
	paths := make([]string, 0, len(values))
	for _, value := range values {
		if value == nil || strings.TrimSpace(*value) != *value {
			return nil, unavailable()
		}
		if err := validateWorkspaceSubpath(*value); err != nil {
			return nil, unavailable()
		}
		// Preserve stored authority byte-for-byte, including legacy empty entries.
		paths = append(paths, *value)
	}
	return paths, nil
}
