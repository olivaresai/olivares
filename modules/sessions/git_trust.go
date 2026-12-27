// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/api/oas"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/accounthome"
	"github.com/olivaresai/olivares/modules/sessions/confine"
	"github.com/olivaresai/olivares/modules/sessions/gitguard"
	"github.com/olivaresai/olivares/sdk/gitlayout"
)

// A person accepts a Git repository's configuration exactly as it is now: the digest the
// guard computes of it (gitguard.Report.Digest) is written to the person's acceptance file,
// under the accounts root's git-trust folder (accounthome.GitTrustRootDir/<tenant>/<user>/
// accounthome.GitTrustDir), which the engine alone writes and the person's terminal reads. A later change to the configuration or the hooks changes the
// digest and the acceptance no longer holds. Only a person accepts: the routes refuse an API
// token, a session's credential and an agent, and the deployment's step-up applies, as for
// opening a terminal.

// gitTrustFile is the acceptance file in the person's git-trust directory: one line per
// repository, its digest, a tab and its common Git directory.
const gitTrustFile = "accepted"

// Error codes of the routes' refusals.
const (
	gitTrustCodeChanged  = "git_repository_changed"
	gitTrustCodeBlocked  = "git_repository_cannot_be_accepted"
	gitTrustCodeNotGit   = "git_repository_not_found"
	gitTrustCodePersonal = "git_trust_person_only"
)

var gitTrustMu sync.Mutex

func (m *Module) gitTrustRoutes(reg api.RouteRegistrar, folder api.EntityRef) {
	reg.HandleEntity("GET", "/workspaces/{ref}/git-trust", permTerminal, folder, m.handleGetGitTrust)
	reg.HandleEntity("POST", "/workspaces/{ref}/git-trust", permTerminal, folder, m.handleAcceptGitRepository)
	reg.HandleEntity("DELETE", "/workspaces/{ref}/git-trust", permTerminal, folder, m.handleUndoGitTrust)
}

func (m *Module) runGitTrustRoutes(reg api.RouteRegistrar, run api.EntityRef) {
	reg.HandleEntity("GET", "/runs/{ref}/git-trust", permTerminal, run, m.handleGetRunGitTrust)
	reg.HandleEntity("POST", "/runs/{ref}/git-trust", permTerminal, run, m.handleAcceptRunGitRepository)
	reg.HandleEntity("DELETE", "/runs/{ref}/git-trust", permTerminal, run, m.handleUndoRunGitTrust)
}

// handleGetRunGitTrust shows the Git repository at the query parameter path in the session's own folder as the guard of the caller's git sees it, as a folder's route does. Only the session's launcher reads it; an API token, a session's credential and an agent are refused.
func (m *Module) handleGetRunGitTrust(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	m.handleGetGitTrust(w, onRunTerminal(r), mc)
}

// handleAcceptRunGitRepository accepts the Git repository at path in the session's own folder for the caller alone, with its configuration and hooks exactly as they are now, as a folder's route does. Only the session's launcher accepts; an API token, a session's credential and an agent are refused.
func (m *Module) handleAcceptRunGitRepository(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	m.handleAcceptGitRepository(w, onRunTerminal(r), mc)
}

// handleUndoRunGitTrust ends the caller's acceptance of the Git repository at the query parameter path in the session's own folder, as a folder's route does.
func (m *Module) handleUndoRunGitTrust(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	m.handleUndoGitTrust(w, onRunTerminal(r), mc)
}

// gitTrustDTO is a repository as the guard sees it for the caller.
type gitTrustDTO struct {
	// Repository is its common Git directory on the server.
	Repository string `json:"repository"`
	// Digest identifies its configuration and hooks as they are now; accepting names it.
	Digest string `json:"digest"`
	// Reasons are what makes it need acceptance: each key outside the allowlist, with its
	// file, and each hook. Empty: Git runs in it untouched.
	Reasons []string `json:"reasons"`
	// Blocked is a configuration no acceptance makes runnable (it includes another file).
	Blocked bool `json:"blocked"`
	// Accepted is whether the caller accepted it as it is now.
	Accepted bool `json:"accepted"`
}

// handleGetGitTrust shows the Git repository at the query parameter path (relative to the folder, "." by default) as the guard of a person's git sees it: its configuration's digest, what needs acceptance (keys that can run a program or send credentials elsewhere, and hooks) and whether the caller accepted it as it is now. It needs what opening a terminal in the folder needs; an API token, a session's credential and an agent are refused.
func (m *Module) handleGetGitTrust(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	dto, _, err := m.gitTrustInspect(w, r, mc, r.URL.Query().Get("path"))
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	if dto != nil {
		writeJSON(w, http.StatusOK, dto)
	}
}

// handleAcceptGitRepository accepts the Git repository at path (relative to the folder) for the caller alone, with its configuration and hooks exactly as they are now: the body gives path and the digest the caller read (GET), and a repository that changed since answers 409 git_repository_changed. Git then runs in it in the caller's terminal, its hooks from a copy the guard checked; any later change ends the acceptance. A configuration that includes another file cannot be accepted (409 git_repository_cannot_be_accepted). It needs what opening a terminal in the folder needs; an API token, a session's credential and an agent are refused.
func (m *Module) handleAcceptGitRepository(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	var body struct {
		Path   string `json:"path"`
		Digest string `json:"digest"`
	}
	if !decodeJSONBody(w, r, &body) {
		return
	}
	dto, user, err := m.gitTrustInspect(w, r, mc, body.Path)
	if err == nil && dto == nil {
		return
	}
	switch {
	case err != nil:
	case dto.Digest != body.Digest:
		err = &codedRunErr{conflictErr("the repository's configuration or hooks changed since you read them; read them again before you accept"), gitTrustCodeChanged}
	case dto.Blocked:
		err = &codedRunErr{conflictErr("this repository's configuration includes another file, which cannot be accepted: copy what it holds into the repository's own configuration"), gitTrustCodeBlocked}
	case len(dto.Reasons) > 0:
		if err = m.auditGitTrust(r.Context(), mc, gitTrustAcceptAction, dto); err == nil {
			err = m.writeGitTrust(mc.Tenant, user, dto.Repository, dto.Digest)
			dto.Accepted = err == nil
		}
	}
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, dto)
}

// handleUndoGitTrust ends the caller's acceptance of the Git repository at the query parameter path (relative to the folder). It needs what opening a terminal in the folder needs; an API token, a session's credential and an agent are refused.
func (m *Module) handleUndoGitTrust(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	dto, user, err := m.gitTrustInspect(w, r, mc, r.URL.Query().Get("path"))
	if err == nil && dto == nil {
		return
	}
	if err == nil {
		if err = m.auditGitTrust(r.Context(), mc, gitTrustUndoAction, dto); err == nil {
			err = m.writeGitTrust(mc.Tenant, user, dto.Repository, "")
			dto.Accepted = false
		}
	}
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, dto)
}

// gitTrustInspect checks the caller as opening a terminal does, refuses any caller that is
// not a person signed in, and reads the repository at rel in the folder. A nil DTO with no
// error means the refusal was written.
func (m *Module) gitTrustInspect(w http.ResponseWriter, r *http.Request, mc api.ModuleContext, rel string) (*gitTrustDTO, string, error) {
	p := mc.Principal
	if p.Kind != auth.KindUser || p.AgentIdentity != "" || !p.SessionScope().IsZero() {
		return nil, "", &codedRunErr{forbiddenErr("only a person signed in accepts a Git repository: an API token, a session or an agent cannot"), gitTrustCodePersonal}
	}
	if _, delegated := p.ActAs(); delegated {
		return nil, "", &codedRunErr{forbiddenErr("only a person signed in accepts a Git repository: a delegated credential cannot"), gitTrustCodePersonal}
	}
	if !m.terminalAllowed(w, r, mc) {
		return nil, "", nil
	}
	user := auth.PersonRefFromActor(terminalWhoOf(mc).Actor).User
	if user == "" {
		return nil, "", &codedRunErr{forbiddenErr("only a person with an account accepts a Git repository"), gitTrustCodePersonal}
	}
	root, err := m.gitTrustFolder(r, mc)
	if err != nil {
		return nil, "", err
	}
	if rel == "" {
		rel = "."
	}
	if filepath.IsAbs(rel) {
		if r, err := filepath.Rel(root, filepath.Clean(rel)); err == nil && (filepath.IsLocal(r) || r == ".") {
			rel = r
		}
	}
	if !filepath.IsLocal(rel) && rel != "." {
		return nil, "", badRequest("path must name a directory inside the folder")
	}
	dir := filepath.Join(root, rel)
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil || !pathWithin(resolved, root) {
		return nil, "", badRequest("path must name a directory inside the folder")
	}
	if err := validateGitPointersWithin(resolved, root); err != nil {
		return nil, "", badRequest(err.Error())
	}
	git, err := exec.LookPath("git")
	if err != nil {
		return nil, "", &runErr{http.StatusServiceUnavailable, "this server has no git"}
	}
	env := gitguard.Env()
	if parent := filepath.Dir(root); parent != root {
		env = append(env, "GIT_CEILING_DIRECTORIES="+parent)
	}
	// Git reads the folder, and a linked worktree's own Git directories outside it, and nothing else.
	policy := confine.Policy{ReadOnly: append([]string{root}, linkedGitDirs(root)...), Protect: m.rt.confineProtect}
	ctx := gitguard.Confined(r.Context(), func(cmd *exec.Cmd) error { return confine.EngineCommand(cmd, policy, false) })
	repo, found, err := gitguard.Locate(ctx, git, resolved, nil, env)
	switch {
	case err != nil:
		return nil, "", badRequest("this Git repository's configuration cannot be read")
	case !found:
		return nil, "", &codedRunErr{&runErr{http.StatusNotFound, "no Git repository there"}, gitTrustCodeNotGit}
	case !gitRepoWithinFolder(repo, root):
		return nil, "", badRequest("this Git repository points outside the folder")
	}
	rep := gitguard.Inspect(ctx, git, repo, gitguard.Where{Folder: root})
	dto := &gitTrustDTO{Repository: repo.CommonDir, Digest: rep.Digest, Reasons: rep.Unaccepted, Blocked: rep.Blocked}
	if dto.Reasons == nil {
		dto.Reasons = []string{}
	}
	if dir := m.gitTrustDir(mc.Tenant, user, false); dir != "" {
		dto.Accepted = len(rep.Unaccepted) > 0 && rep.Runnable(gitguard.ReadAccepted(filepath.Join(dir, gitTrustFile)))
	}
	return dto, user, nil
}

// gitTrustFolder is the root of the folder (or the session's own folder) of the request.
func (m *Module) gitTrustFolder(r *http.Request, mc api.ModuleContext) (string, error) {
	if run, ok := runTerminalOf(r); ok {
		dir, _, err := m.runOwnFolder(r.Context(), mc.Tenant, run, mc.Principal.UserID)
		if err != nil {
			return "", err
		}
		return resolvedPath(dir), nil
	}
	ws, err := m.resolveLaunchWorkspace(r.Context(), mc.Tenant, chi.URLParam(r, "ref"))
	if err != nil {
		return "", err
	}
	if ws == nil {
		return "", badRequest("a folder is required")
	}
	defer ws.close()
	return ws.rootReal, nil
}

// validateGitPointersWithin ensures no .git symlink, gitdir: pointer, commondir, or
// repository configuration file between dir and root redirects git rev-parse outside root
// (except a validated linked worktree of root itself) or hangs on non-regular files before
// git rev-parse is ever started.
func validateGitPointersWithin(dir, root string) error {
	for cur := dir; ; {
		commonCur, err := checkCommonDirWithin(cur, root, "")
		if err != nil {
			return err
		}
		dotgit := filepath.Join(cur, ".git")
		info, err := os.Lstat(dotgit)
		if err == nil {
			entryPath := dotgit
			entryInfo := info
			isSymlink := info.Mode()&os.ModeSymlink != 0
			if isSymlink {
				target, err := filepath.EvalSymlinks(dotgit)
				if err != nil || !pathWithin(target, root) {
					return errors.New("this Git repository points outside the folder")
				}
				tinfo, err := os.Lstat(target)
				if err != nil {
					return errors.New("this Git repository's .git entry cannot be read")
				}
				entryPath = target
				entryInfo = tinfo
			}
			switch {
			case entryInfo.Mode().IsRegular():
				allowLinked := cur == root && !isSymlink
				target, ok := readGitPointer(entryPath, cur, "gitdir: ", root, allowLinked)
				if !ok {
					return errors.New("this Git repository's pointer cannot be read")
				}
				if pathWithin(target, root) {
					commonDir, err := checkCommonDirWithin(target, root, "")
					if err != nil {
						return err
					}
					if err := checkGitDirConfigsWithin(target, commonDir, []string{root}); err != nil {
						return err
					}
				} else if layout, valid := gitlayout.ReadReal(root); allowLinked && valid && target == layout.GitDir {
					commonDir, err := checkCommonDirWithin(target, root, layout.CommonDir)
					if err != nil {
						return err
					}
					if err := checkGitDirConfigsWithin(target, commonDir, []string{root, layout.GitDir, layout.CommonDir}); err != nil {
						return err
					}
				} else {
					return errors.New("this Git repository points outside the folder")
				}
			case entryInfo.IsDir():
				commonDir, err := checkCommonDirWithin(entryPath, root, "")
				if err != nil {
					return err
				}
				if err := checkGitDirConfigsWithin(entryPath, commonDir, []string{root}); err != nil {
					return err
				}
			default:
				return errors.New("this Git repository's .git entry cannot be read")
			}
			// Continue walking up to root rather than returning early: an empty or invalid
			// sub/.git/ directory does not stop git rev-parse from walking up into a parent
			// repository inside root.
		}
		if isBareGitDir(cur) {
			if err := checkGitDirConfigsWithin(cur, commonCur, []string{root}); err != nil {
				return err
			}
		}
		if cur == root {
			return nil
		}
		next := filepath.Dir(cur)
		if next == cur {
			return nil
		}
		cur = next
	}
}

func isBareGitDir(dir string) bool {
	if _, err := os.Lstat(filepath.Join(dir, "HEAD")); err != nil {
		return false
	}
	if _, err := os.Lstat(filepath.Join(dir, "objects")); err == nil {
		return true
	}
	if _, err := os.Lstat(filepath.Join(dir, "commondir")); err == nil {
		return true
	}
	return false
}

func checkGitDirConfigsWithin(gitDir, commonDir string, allowedDirs []string) error {
	dirs := []string{commonDir}
	if gitDir != "" && gitDir != commonDir {
		dirs = append(dirs, gitDir)
	}
	for _, d := range dirs {
		if d == "" {
			continue
		}
		for _, name := range []string{"config", "config.worktree"} {
			if err := gitguard.ValidateConfigFile(filepath.Join(d, name), allowedDirs); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkCommonDirWithin(gitDir, root, allowedOutsideCommon string) (string, error) {
	cd := filepath.Join(gitDir, "commondir")
	info, err := os.Lstat(cd)
	if err != nil {
		return gitDir, nil
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return "", errors.New("this Git repository points outside the folder")
	}
	if gitlayout.NamesItself(gitDir) {
		return gitDir, nil
	}
	target, ok := readGitPointer(cd, gitDir, "", root, allowedOutsideCommon != "")
	if !ok {
		return "", errors.New("this Git repository points outside the folder")
	}
	if pathWithin(target, root) {
		return target, nil
	}
	if allowedOutsideCommon != "" && target == allowedOutsideCommon {
		return target, nil
	}
	return "", errors.New("this Git repository points outside the folder")
}

func readGitPointer(file, baseDir, prefix, root string, allowLinkedOutside bool) (string, bool) {
	raw, err := gitguard.ReadSmallRegularFile(file, 8192)
	if err != nil {
		return "", false
	}
	target, ok := strings.CutPrefix(strings.TrimRight(string(raw), "\r\n"), prefix)
	if !ok || target == "" || strings.ContainsAny(target, "\r\n\x00") {
		return "", false
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(baseDir, target)
	}
	cleaned := filepath.Clean(target)
	if !allowLinkedOutside && !pathWithin(cleaned, root) {
		return cleaned, true
	}
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
		return resolved, true
	}
	return cleaned, true
}

func gitRepoWithinFolder(repo gitguard.Repo, root string) bool {
	if repo.TopLevel != "" && !pathWithin(resolvedPath(repo.TopLevel), root) {
		return false
	}
	gitDir := resolvedPath(repo.GitDir)
	commonDir := resolvedPath(repo.CommonDir)
	if pathWithin(gitDir, root) && pathWithin(commonDir, root) {
		return true
	}
	if layout, ok := gitlayout.ReadReal(root); ok && gitDir == layout.GitDir && commonDir == layout.CommonDir {
		return true
	}
	return false
}

// gitTrustDir is the person's git-trust directory under the accounts root's git-trust
// folder: made when create is set and it is missing; "" when the person has no account, the
// accounts root is not set, or it cannot be made.
func (m *Module) gitTrustDir(tenant model.TenantID, user string, create bool) string {
	if user == "" || m.accountsRoot == "" {
		return ""
	}
	rel, err := accounthome.Person{Tenant: tenant.String(), User: user}.GitTrustRelative()
	if err != nil {
		return ""
	}
	if !create {
		canonical, err := plannedAccountRoot(m.accountsRoot)
		if err != nil {
			return ""
		}
		return filepath.Join(canonical, filepath.FromSlash(rel))
	}
	dir, err := m.makePrivateAccountDir(rel)
	if err != nil {
		m.warnf("sessions: a person's accepted Git repositories cannot be kept", "error", err.Error())
		return ""
	}
	return dir
}

// writeGitTrust sets the person's acceptance of repository to digest ("" ends it).
func (m *Module) writeGitTrust(tenant model.TenantID, user, repository, digest string) error {
	if strings.ContainsAny(repository, "\n\r\t\x00") || strings.ContainsAny(digest, "\n\r\t\x00") {
		return badRequest("invalid Git repository path or digest")
	}
	unavailable := &runErr{http.StatusServiceUnavailable, "your accepted Git repositories cannot be kept on this server; an administrator finds the cause in the server log"}
	rel, err := accounthome.Person{Tenant: tenant.String(), User: user}.GitTrustRelative()
	if err != nil || m.gitTrustDir(tenant, user, true) == "" {
		return unavailable
	}
	canonical, err := plannedAccountRoot(m.accountsRoot)
	if err != nil {
		return unavailable
	}
	root, err := openAccountRoot(m.accountsRoot, canonical)
	if err != nil {
		return unavailable
	}
	defer root.Close()
	gitTrustMu.Lock()
	defer gitTrustMu.Unlock()
	if err := accountDirectory(root, rel); err != nil {
		m.warnf("sessions: a person's accepted Git repositories cannot be kept", "error", err.Error())
		return unavailable
	}
	name := filepath.Join(rel, gitTrustFile)
	old, err := root.ReadFile(name)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		m.warnf("sessions: a person's accepted Git repositories cannot be read", "error", err.Error())
		return unavailable
	}
	var out bytes.Buffer
	sc := bufio.NewScanner(bytes.NewReader(old))
	for sc.Scan() {
		if _, repo, ok := strings.Cut(sc.Text(), "\t"); ok && repo != repository {
			out.WriteString(sc.Text() + "\n")
		}
	}
	if digest != "" {
		out.WriteString(digest + "\t" + repository + "\n")
	}
	tmp := name + ".new"
	err = root.WriteFile(tmp, out.Bytes(), 0o600)
	if err == nil {
		err = root.Rename(tmp, name)
	}
	if err != nil {
		m.warnf("sessions: a person's accepted Git repositories cannot be written", "error", err.Error())
		return unavailable
	}
	return nil
}

const (
	gitTrustAcceptAction = "sessions.git_trust.accept"
	gitTrustUndoAction   = "sessions.git_trust.undo"
)

// auditGitTrust records an acceptance or its end in the audit ledger, before it is written:
// one the ledger cannot record is not made.
func (m *Module) auditGitTrust(ctx context.Context, mc api.ModuleContext, action string, dto *gitTrustDTO) error {
	err := mc.Data.Mutate(ctx, func(sc store.Scope) error {
		_, e := sc.Audit().Append(ctx, model.AuditDraft{
			Actor: mc.Principal.Actor(), ActorKind: mc.Principal.ActorKind(),
			Action: action, TargetKind: "sessions.git_repository", TargetID: model.ID(dto.Digest),
			Meta: map[string]any{"repository": dto.Repository, "reasons": dto.Reasons},
		})
		return e
	})
	if err != nil {
		m.warnf("sessions: a Git acceptance could not be recorded", "err", redactErr(err))
		return &runErr{http.StatusServiceUnavailable, "the audit ledger could not record it, so nothing changed"}
	}
	return nil
}

// sessionsGitTrustResponses publishes the answers of a folder's Git acceptance routes.
func sessionsGitTrustResponses(method, pattern string) (map[string]any, bool) {
	switch method + " " + pattern {
	case http.MethodGet + " /workspaces/{ref}/git-trust", http.MethodPost + " /workspaces/{ref}/git-trust", http.MethodDelete + " /workspaces/{ref}/git-trust",
		http.MethodGet + " /runs/{ref}/git-trust", http.MethodPost + " /runs/{ref}/git-trust", http.MethodDelete + " /runs/{ref}/git-trust":
	default:
		return nil, false
	}
	responses := api.GenericModuleResponses()
	responses["200"] = oas.JSONRespSchema("The Git repository as the guard of a person's git sees it, and whether the caller accepted it as it is now", sessionsClosureClosedObject(oas.Obj(
		"repository", oas.Obj("type", "string", "description", "The repository's common Git directory on the server."),
		"digest", oas.Obj("type", "string", "pattern", "^[0-9a-f]{64}$", "description", "Identifies its configuration and hooks as they are now; accepting names it."),
		"reasons", oas.Obj("type", "array", "items", oas.Obj("type", "string"), "description", "What needs acceptance: each key that can run a program or send credentials elsewhere, with its file, and each hook. Empty: git runs there untouched."),
		"blocked", oas.Obj("type", "boolean", "description", "Its configuration includes another file, which cannot be accepted."),
		"accepted", oas.Obj("type", "boolean", "description", "The caller accepted it as it is now."),
	), "repository", "digest", "reasons", "blocked", "accepted"))
	return responses, true
}

func sessionsGitTrustAcceptSchema() map[string]any {
	return sessionsClosureClosedObject(oas.Obj(
		"path", oas.Obj("type", "string", "description", "The repository: a directory inside the folder, relative to it or from the server's root."),
		"digest", oas.Obj("type", "string", "pattern", "^[0-9a-f]{64}$", "description", "The digest the caller read (GET); a repository that changed since answers 409 git_repository_changed."),
	), "path", "digest")
}
