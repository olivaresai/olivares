// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// workspace_remote.go is a registered folder's own remote: where Changes publishes a session's commits, and the credential the
// engine publishes with. The folder's registrar sets it: the person of a personal
// folder for their own folder, an administrator of folders (sessions:workspace:admin)
// for a folder with no person. An administrator reads and removes any folder's
// remote and never sets a personal folder's on its person's behalf. The credential
// is sealed outside this module (ProviderSecretVault) and never enters a session; the
// record keeps only the vault's locator. The remote is where Changes publishes,
// never a network destination: it changes nothing a terminal or session reaches.

// The folder remote's columns, appended to the folder record (nullable: a folder
// registered before them has none).
const (
	colWsRemote       = "approved_remote"
	colWsRemoteKind   = "approved_remote_kind"
	colWsRemoteBase   = "approved_remote_base"
	colWsRemoteSecret = "approved_remote_secret"
	colWsRemoteBy     = "approved_remote_by"
	colWsRemoteAt     = "approved_remote_at"
)

// The kinds of a folder's remote: the forges a pull request is opened on, and a
// plain Git server that takes only the push.
var folderRemoteKinds = map[string]bool{"github": true, "gitlab": true, "gitea": true, "forgejo": true, "git": true}

// maxRemoteCredential bounds the token a remote is set with.
const maxRemoteCredential = 4096

var remotePathRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*(/[A-Za-z0-9][A-Za-z0-9._-]*)+$`)

// FolderRemote is a folder's remote as the composition root reads it to publish:
// never its credential, which only OpenFolderRemoteCredential hands out.
type FolderRemote struct {
	Ref        string
	ResourceID model.ID
	// Department is the department the folder belongs to; zero for none.
	Department model.ID
	// Remote is the repository's https URL; Kind is github, gitlab, gitea, forgejo or
	// git; Base is the branch a pull request goes into.
	Remote, Kind, Base string
	// Owner and Name are the repository's path on its server (owner/name); Host is
	// its host name.
	Host, Owner, Name string
	SetBy, SetAt      string
}

// PullRequests reports whether a pull request is opened on this remote's server.
func (r FolderRemote) PullRequests() bool { return r.Kind != "git" }

// FolderRemoteHook is told, after the change is stored, that a folder's remote was
// set (remote non-nil) or removed (nil). The composition root keeps the publication
// path in step with it. An error undoes the change.
type FolderRemoteHook func(ctx context.Context, tenant model.TenantID, folder model.ID, remote *FolderRemote, actor auth.Principal) error

// folderRemoteVaultName is the vault handle of one folder's remote credential:
// derived from the folder's ref, never from anything typed.
func folderRemoteVaultName(ref string) string { return "sessions/folder-remote/" + ref }

// folderRemoteDTO is the API shape of a folder's remote. It never carries the
// credential.
type folderRemoteDTO struct {
	WorkspaceRef string `json:"workspace_ref"`
	Remote       string `json:"remote,omitempty"`
	Kind         string `json:"kind,omitempty"`
	Base         string `json:"base,omitempty"`
	PullRequests bool   `json:"pull_requests"`
	SetBy        string `json:"set_by,omitempty"`
	SetAt        string `json:"set_at,omitempty"`
	// CanSet says whether the caller may set this folder's remote (its registrar).
	CanSet bool `json:"can_set"`
}

type folderRemoteInput struct {
	Remote     string `json:"remote"`
	Kind       string `json:"kind"`
	Base       string `json:"base"`
	Credential string `json:"credential"`
}

// parseFolderRemote checks a remote as it is set: an https URL of a repository on a
// named host, of a known kind, with a valid base branch and a credential.
func parseFolderRemote(in folderRemoteInput) (FolderRemote, error) {
	kind := strings.ToLower(strings.TrimSpace(in.Kind))
	if kind == "" {
		kind = "git"
	}
	if !folderRemoteKinds[kind] {
		return FolderRemote{}, badRequest("kind is github, gitlab, gitea, forgejo or git")
	}
	raw := strings.TrimSpace(in.Remote)
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return FolderRemote{}, badRequest("remote is the repository's https address, such as https://git.example.com/team/project.git, with no user, query or fragment")
	}
	host := strings.ToLower(u.Hostname())
	if host == "" || net.ParseIP(host) != nil {
		return FolderRemote{}, badRequest("remote names its server by a host name")
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return FolderRemote{}, badRequest("remote names a server of the organization, not this machine")
	}
	if p := u.Port(); p != "" && p != "443" {
		return FolderRemote{}, badRequest("remote is served on port 443")
	}
	path := strings.TrimSuffix(strings.Trim(u.Path, "/"), ".git")
	if !remotePathRe.MatchString(path) || strings.Contains(path, "..") {
		return FolderRemote{}, badRequest("remote names a repository: https://<host>/<owner>/<name>")
	}
	owner, name := path[:strings.LastIndex(path, "/")], path[strings.LastIndex(path, "/")+1:]
	if kind != "gitlab" && kind != "git" && strings.Contains(owner, "/") {
		return FolderRemote{}, badRequest("remote names a repository: https://<host>/<owner>/<name>")
	}
	base := strings.TrimSpace(in.Base)
	if base == "" {
		base = "main"
	}
	if !validRemoteBranch(base) {
		return FolderRemote{}, badRequest("base is a branch name, such as main")
	}
	cred := strings.TrimSpace(in.Credential)
	if cred == "" {
		return FolderRemote{}, badRequest("credential is required: a token of an account that may push to the repository and open pull requests there")
	}
	if len(cred) > maxRemoteCredential || strings.IndexFunc(cred, invisibleInName) >= 0 || strings.ContainsAny(cred, " \t") {
		return FolderRemote{}, badRequest("credential is one token, with no spaces or control characters")
	}
	// A plain Git server takes the credential as an https user and password.
	if user, secret, ok := strings.Cut(cred, ":"); kind == "git" && (!ok || user == "" || secret == "") {
		return FolderRemote{}, badRequest("for a plain Git server, credential is <user>:<token or password>")
	}
	return FolderRemote{Remote: "https://" + host + "/" + path + ".git", Kind: kind, Base: base, Host: host, Owner: owner, Name: name}, nil
}

var remoteBranchRe = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)

func validRemoteBranch(b string) bool {
	return len(b) <= 200 && remoteBranchRe.MatchString(b) && !strings.Contains(b, "..") && !strings.HasPrefix(b, "/") &&
		!strings.HasSuffix(b, "/") && !strings.HasSuffix(b, ".lock") && !strings.Contains(b, "//")
}

// folderRemoteFrom reads the remote of a folder record ("" Remote: none).
func folderRemoteFrom(rec model.Record, department model.ID) FolderRemote {
	r := FolderRemote{
		Ref: rec.String(colWsRef), ResourceID: model.ID(rec.String(model.ColID)), Department: department,
		Remote: rec.String(colWsRemote), Kind: rec.String(colWsRemoteKind), Base: rec.String(colWsRemoteBase),
		SetBy: rec.String(colWsRemoteBy), SetAt: rec.String(colWsRemoteAt),
	}
	if u, err := url.Parse(r.Remote); err == nil && r.Remote != "" {
		path := strings.TrimSuffix(strings.Trim(u.Path, "/"), ".git")
		if i := strings.LastIndex(path, "/"); i > 0 {
			r.Host, r.Owner, r.Name = strings.ToLower(u.Hostname()), path[:i], path[i+1:]
		}
	}
	return r
}

func (r FolderRemote) dto(canSet bool) folderRemoteDTO {
	return folderRemoteDTO{WorkspaceRef: r.Ref, Remote: r.Remote, Kind: r.Kind, Base: r.Base, PullRequests: r.Remote != "" && r.PullRequests(),
		SetBy: r.SetBy, SetAt: r.SetAt, CanSet: canSet}
}

// folderRegistrar answers who sets the folder's remote: for a personal folder its
// person, else an administrator of folders. nil when the caller is it; otherwise the
// refusal, 404 where the folder is another person's and so not the caller's to know.
func (m *Module) folderRegistrar(ctx context.Context, mc api.ModuleContext, owner string) error {
	if isSessionOrAgentPrincipal(mc.Principal) {
		return forbiddenErr("a person sets a folder's remote, not a session or an agent")
	}
	if strings.HasPrefix(owner, personalOwnerPrefix) {
		if personalFolderOwner(mc.Principal) != owner {
			return errWorkspaceNotFound
		}
		return nil
	}
	return m.authorizeWorkspaceRight(ctx, mc, permWsAdmin, auth.TrusteeModify, mc.Resource)
}

// isSessionOrAgentPrincipal reports a non-human agent identity or a coding-agent work
// session credential (distinct from a human user's tenant-scoped login session).
func isSessionOrAgentPrincipal(p auth.Principal) bool {
	return p.AgentIdentity != "" || p.SessionIdentity != "" || p.IsWorkSessionCredential()
}

// folderOwner reads the person a folder belongs to ("" for none) and its department.
func (m *Module) folderOwner(ctx context.Context, tenant model.TenantID, resource model.ID) (owner string, department model.ID, err error) {
	err = m.Data.View(ctx, tenant, func(sc store.Scope) error {
		res, err := sc.Resources().Get(ctx, resource)
		if err != nil {
			return err
		}
		owner, department = res.Owner, res.WorkspaceID
		return nil
	})
	return owner, department, err
}

// handleGetWorkspaceRemote answers the folder's remote, never its credential, to whoever
// may read the folder and to an administrator of folders (excluding another active person's
// «My files»); can_set says whether the caller may set it.
func (m *Module) handleGetWorkspaceRemote(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	rec, err := m.loadWorkspaceRec(r.Context(), mc.Tenant, chi.URLParam(r, "ref"))
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	if err := m.activePersonalHomeRefusal(r.Context(), mc, rec); err != nil {
		writeRunErr(w, r, err)
		return
	}
	// An administrator of folders reads a shared folder's, an admin-registered owned
	// folder's, or a leaver's remote (not an active person's «My files»); anyone else
	// reads it with the folder.
	if m.authorizeWorkspaceRight(r.Context(), mc, permWsAdmin, auth.TrusteeModify, mc.Resource) != nil &&
		!m.workspaceAllowed(w, r, mc, permWsRead, auth.TrusteeRead) {
		return
	}
	owner, department, err := m.folderOwner(r.Context(), mc.Tenant, model.ID(rec.String(model.ColID)))
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	can := m.folderRegistrar(r.Context(), mc, owner) == nil
	writeJSON(w, http.StatusOK, folderRemoteFrom(rec, department).dto(can))
}

// handleSetWorkspaceRemote sets the folder's remote and the credential the engine
// publishes with, sealed outside this module. Only the folder's registrar sets it. A
// folder the caller may not see never reaches it (folderRoutes).
func (m *Module) handleSetWorkspaceRemote(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	var in folderRemoteInput
	if !decodeJSONBody(w, r, &in) {
		return
	}
	defer func() { in.Credential = "" }()
	out, err := m.setWorkspaceRemote(r.Context(), mc, chi.URLParam(r, "ref"), in)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// handleDeleteWorkspaceRemote removes the folder's remote and destroys its credential:
// its registrar, or an administrator of folders except on another active person's «My files».
func (m *Module) handleDeleteWorkspaceRemote(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	out, err := m.removeWorkspaceRemote(r.Context(), mc, chi.URLParam(r, "ref"))
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// remoteRegistrarOf reads the folder ref and its department, or the refusal of a caller
// who is not the folder's registrar (folderRegistrar). The context it answers carries the
// admitted folder, for the write of its record (withAdmittedFolder).
func (m *Module) remoteRegistrarOf(ctx context.Context, mc api.ModuleContext, ref string) (context.Context, model.Record, model.ID, error) {
	if m.Data == nil {
		return nil, nil, "", &runErr{http.StatusServiceUnavailable, "workspace registry not available"}
	}
	rec, err := m.loadWorkspaceRec(ctx, mc.Tenant, ref)
	if err != nil {
		return nil, nil, "", err
	}
	owner, department, err := m.folderOwner(ctx, mc.Tenant, recordID(rec))
	if err != nil {
		return nil, nil, "", err
	}
	if err := m.folderRegistrar(ctx, mc, owner); err != nil {
		return nil, nil, "", err
	}
	return withAdmittedFolder(ctx, mc, recordID(rec), owner, department), rec, department, nil
}

func (m *Module) setWorkspaceRemote(ctx context.Context, mc api.ModuleContext, ref string, in folderRemoteInput) (folderRemoteDTO, error) {
	ctx, rec, department, err := m.remoteRegistrarOf(ctx, mc, ref)
	if err != nil {
		return folderRemoteDTO{}, err
	}
	resource := model.ID(rec.String(model.ColID))
	if m.rt.ProviderVault == nil {
		return folderRemoteDTO{}, &runErr{http.StatusServiceUnavailable, "the server has no sealed store to keep the remote's credential; a folder's remote cannot be set"}
	}
	remote, err := parseFolderRemote(in)
	if err != nil {
		return folderRemoteDTO{}, err
	}
	// Seal first: a fresh handle per write, so the stored locator never names a value
	// that is half replaced. The previous one is destroyed once the new one is stored.
	locator, err := m.rt.ProviderVault.Seal(ctx, mc.Principal, mc.Tenant, folderRemoteVaultName(ref)+"/"+string(model.NewID()), []byte(strings.TrimSpace(in.Credential)))
	if err != nil {
		return folderRemoteDTO{}, errors.Join(&runErr{http.StatusServiceUnavailable, "the remote's credential could not be sealed"}, err)
	}
	var previous string
	var stored FolderRemote
	// What the folder held before this write, so a write the publication path cannot
	// follow puts it back whole, its previous credential's locator included.
	before := map[string]any{}
	err = m.Data.Mutate(folderWriteContext(ctx), mc.Tenant, func(sc store.Scope) error {
		repo, rec, err := lockAdmittedFolder(ctx, sc, ref)
		if err != nil {
			return err
		}
		for _, col := range folderRemoteColumns {
			before[col] = rec[col]
		}
		previous = rec.String(colWsRemoteSecret)
		rec[colWsRemote], rec[colWsRemoteKind], rec[colWsRemoteBase] = remote.Remote, remote.Kind, remote.Base
		rec[colWsRemoteSecret], rec[colWsRemoteBy], rec[colWsRemoteAt] = locator, mc.Principal.Actor(), model.NewTimestamp(m.now()).String()
		updated, err := repo.Update(ctx, rec)
		if err != nil {
			return err
		}
		stored = folderRemoteFrom(updated, department)
		return appendWorkspaceAudit(ctx, sc, wsMutationInput{
			workspaceID: resource, workspaceRef: ref, op: "set-remote", path: rec.String(colWsRootPath),
			contentHash: sha256Hex([]byte(remote.Kind + " " + remote.Remote + " " + remote.Base)),
			actor:       mc.Principal.Actor(), actorKind: mc.Principal.ActorKind(),
			meta: map[string]any{"remote": remote.Remote, "kind": remote.Kind, "base": remote.Base},
		})
	})
	if err != nil {
		m.revokeRemoteSecret(ctx, mc.Principal, mc.Tenant, locator)
		return folderRemoteDTO{}, err
	}
	if m.rt.FolderRemoteHook != nil {
		if herr := m.rt.FolderRemoteHook(folderWriteContext(ctx), mc.Tenant, resource, &stored, mc.Principal); herr != nil {
			return folderRemoteDTO{}, errors.Join(m.undoWorkspaceRemote(ctx, mc, ref, resource, department, before, locator), herr)
		}
	}
	if previous != "" && previous != locator {
		m.revokeRemoteSecret(ctx, mc.Principal, mc.Tenant, previous)
	}
	return stored.dto(true), nil
}

// folderRemoteColumns are the columns of a folder's remote, in one place for the write
// that sets them, the one that clears them and the one that puts them back.
var folderRemoteColumns = []string{colWsRemote, colWsRemoteKind, colWsRemoteBase, colWsRemoteSecret, colWsRemoteBy, colWsRemoteAt}

// undoWorkspaceRemote puts back what the folder held before a write the publication path
// could not follow: the six columns, the previous credential's locator included, under
// their own audit event; then it destroys the credential the write sealed, and asks the
// publication path to follow the folder's previous remote again. Its answer says what
// holds.
func (m *Module) undoWorkspaceRemote(ctx context.Context, mc api.ModuleContext, ref string, resource, department model.ID, before map[string]any, written string) error {
	// The undo runs to its end even when the caller went away: half an undo is the defect.
	ctx = context.WithoutCancel(ctx)
	var restored FolderRemote
	replaced := false
	err := m.Data.Mutate(folderWriteContext(ctx), mc.Tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(workspaceKind)
		if err != nil {
			return err
		}
		rec, err := lockWorkspaceRec(ctx, repo, ref)
		if err != nil {
			return err
		}
		if rec.String(colWsRemoteSecret) != written {
			// Another write replaced this one meanwhile: it is that write's to keep.
			replaced = true
			return nil
		}
		for _, col := range folderRemoteColumns {
			rec[col] = before[col]
		}
		updated, err := repo.Update(ctx, rec)
		if err != nil {
			return err
		}
		restored = folderRemoteFrom(updated, department)
		return appendWorkspaceAudit(ctx, sc, wsMutationInput{
			workspaceID: resource, workspaceRef: ref, op: "set-remote-undone", path: rec.String(colWsRootPath),
			contentHash: sha256Hex([]byte(restored.Kind + " " + restored.Remote + " " + restored.Base)),
			actor:       mc.Principal.Actor(), actorKind: mc.Principal.ActorKind(),
			meta: map[string]any{"remote": restored.Remote},
		})
	})
	if err != nil {
		// The new remote stays stored, with its credential: say so rather than "nothing".
		return errors.Join(&runErr{http.StatusServiceUnavailable, "the folder's new remote could not be set up for publication, and its previous remote could not be put back: the folder now names the new remote, which Changes may not publish to; set the remote again"}, err)
	}
	m.revokeRemoteSecret(ctx, mc.Principal, mc.Tenant, written)
	if replaced {
		return &runErr{http.StatusServiceUnavailable, "the folder's remote could not be set up for publication; the folder keeps the remote set after this one"}
	}
	if restored.Remote == "" {
		return &runErr{http.StatusServiceUnavailable, "the folder's remote could not be set up for publication; nothing was changed"}
	}
	if herr := m.rt.FolderRemoteHook(folderWriteContext(ctx), mc.Tenant, resource, &restored, mc.Principal); herr != nil {
		return errors.Join(&runErr{http.StatusServiceUnavailable, "the folder's new remote could not be set up for publication, so the folder keeps its previous remote and token; publishing to it could not be confirmed, so set it again"}, herr)
	}
	return &runErr{http.StatusServiceUnavailable, "the folder's new remote could not be set up for publication; the folder keeps its previous remote and token"}
}

func (m *Module) removeWorkspaceRemote(ctx context.Context, mc api.ModuleContext, ref string) (folderRemoteDTO, error) {
	if m.Data == nil {
		return folderRemoteDTO{}, &runErr{http.StatusServiceUnavailable, "workspace registry not available"}
	}
	rec, err := m.loadWorkspaceRec(ctx, mc.Tenant, ref)
	if err != nil {
		return folderRemoteDTO{}, err
	}
	if err := m.activePersonalHomeRefusal(ctx, mc, rec); err != nil {
		return folderRemoteDTO{}, err
	}
	owner, department, err := m.folderOwner(ctx, mc.Tenant, model.ID(rec.String(model.ColID)))
	if err != nil {
		return folderRemoteDTO{}, err
	}
	// The registrar, or an administrator of folders (not on another active person's «My files»).
	if err := m.folderRegistrar(ctx, mc, owner); err != nil {
		if aerr := m.authorizeWorkspaceRight(ctx, mc, permWsAdmin, auth.TrusteeModify, mc.Resource); aerr != nil || isSessionOrAgentPrincipal(mc.Principal) {
			return folderRemoteDTO{}, err
		}
	}
	ctx = withAdmittedFolder(ctx, mc, recordID(rec), owner, department)
	out, err := m.clearWorkspaceRemote(ctx, mc, ref, department, "remove-remote")
	if err != nil {
		return folderRemoteDTO{}, err
	}
	if m.rt.FolderRemoteHook != nil {
		if herr := m.rt.FolderRemoteHook(folderWriteContext(ctx), mc.Tenant, model.ID(rec.String(model.ColID)), nil, mc.Principal); herr != nil {
			return folderRemoteDTO{}, errors.Join(&runErr{http.StatusServiceUnavailable, "the folder's remote was removed, and its publication could not be withdrawn yet; remove it again"}, herr)
		}
	}
	out.CanSet = m.folderRegistrar(ctx, mc, owner) == nil
	return out, nil
}

// clearWorkspaceRemote removes the remote from the record, then destroys its credential.
func (m *Module) clearWorkspaceRemote(ctx context.Context, mc api.ModuleContext, ref string, department model.ID, op string) (folderRemoteDTO, error) {
	var locator string
	var out FolderRemote
	err := m.Data.Mutate(folderWriteContext(ctx), mc.Tenant, func(sc store.Scope) error {
		repo, rec, err := lockAdmittedFolder(ctx, sc, ref)
		if err != nil {
			return err
		}
		locator = rec.String(colWsRemoteSecret)
		had := rec.String(colWsRemote)
		for _, col := range folderRemoteColumns {
			rec[col] = nil
		}
		updated, err := repo.Update(ctx, rec)
		if err != nil {
			return err
		}
		out = folderRemoteFrom(updated, department)
		if had == "" {
			return nil
		}
		return appendWorkspaceAudit(ctx, sc, wsMutationInput{
			workspaceID: model.ID(rec.String(model.ColID)), workspaceRef: ref, op: op, path: rec.String(colWsRootPath),
			contentHash: sha256Hex([]byte(had)), actor: mc.Principal.Actor(), actorKind: mc.Principal.ActorKind(),
			meta: map[string]any{"remote": had},
		})
	})
	if err != nil {
		return folderRemoteDTO{}, err
	}
	if locator != "" {
		m.revokeRemoteSecret(ctx, mc.Principal, mc.Tenant, locator)
	}
	return out.dto(false), nil
}

func (m *Module) revokeRemoteSecret(ctx context.Context, actor auth.Principal, tenant model.TenantID, locator string) {
	if m.rt.ProviderVault == nil || locator == "" {
		return
	}
	if err := m.rt.ProviderVault.Revoke(context.WithoutCancel(ctx), actor, tenant, locator); err != nil && m.log != nil {
		m.warnf("sessions: could not destroy a folder remote's superseded credential", "err", redactErr(err))
	}
}

// FolderRemoteOf is the remote of the folder whose resource is folder, for the
// composition root's publication custody. A folder with none answers
// store.ErrNotFound.
func (m *Module) FolderRemoteOf(ctx context.Context, tenant model.TenantID, folder model.ID) (FolderRemote, error) {
	if m.Data == nil {
		return FolderRemote{}, store.ErrNotFound
	}
	var out FolderRemote
	err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(workspaceKind)
		if err != nil {
			return err
		}
		rec, err := repo.Get(ctx, folder)
		if err != nil {
			return err
		}
		res, err := sc.Resources().Get(ctx, folder)
		if err != nil {
			return err
		}
		out = folderRemoteFrom(rec, res.WorkspaceID)
		if out.Remote == "" || rec.String(colWsState) != wsActive {
			return store.ErrNotFound
		}
		return nil
	})
	return out, err
}

// OpenFolderRemoteCredential is the credential of the folder's remote, for the one
// publication about to use it. The caller holds it for that operation only and never
// stores, logs or returns it. The vault records the use as the publication's: the person,
// session and binding ctx names (gitpublish custody's openFolderHost).
func (m *Module) OpenFolderRemoteCredential(ctx context.Context, tenant model.TenantID, folder model.ID) ([]byte, error) {
	if m.Data == nil || m.rt.ProviderVault == nil {
		return nil, fmt.Errorf("sessions: no sealed store for a folder remote's credential")
	}
	var locator string
	err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(workspaceKind)
		if err != nil {
			return err
		}
		rec, err := repo.Get(ctx, folder)
		if err != nil {
			return err
		}
		locator = rec.String(colWsRemoteSecret)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if locator == "" {
		return nil, store.ErrNotFound
	}
	return m.rt.ProviderVault.Open(auth.WithSecretUse(ctx, auth.SecretUseFrom(ctx, auth.SecretUsePublish)), tenant, locator)
}
