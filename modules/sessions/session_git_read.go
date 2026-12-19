// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

// A SESSION'S GITHUB READ CREDENTIAL.
//
// A launch may name ONE approved publication repository binding
// ("<binding id>:<owner>/<name>", the id gitpublish targets use) in git_read. The
// engine mints a GitHub App installation token for that repository with
// contents:read only (valid about one hour), writes it to a file under
// run/<run_ref> the child may read, and points git at it with a credential helper
// for that repository's URL. The child's environment carries the helper and the
// file path, never the token. The token is revoked and the 0600 file scrubbed and
// removed on every error path and when the launch ends, and the ledger's launch
// event names the binding and the expiry.
//
// The App key (the publication credential) never leaves the engine. A kind
// without a narrow read capability (GitLab or plain git) is refused. A launch
// whose network is confined reaches the repository's host and port beside its
// provider, as an approved remote does. Who may: the
// tenant administration secret_env needs, asked again on resume. For that
// repository the session's helper is git's only one, so a tool home whose own git
// configuration stores credentials (credential.helper=store) keeps no copy of the
// token after a clone.
//
// Any 0600 credential file left by an abrupt engine exit (SIGKILL) is removed at
// startup by sweepRunFiles (run_files_sweep.go) and also swept opportunistically
// by maybeSweepStaleGitReadFiles once past token expiry, with ownership, prefix, mode,
// and active-session checks so live runs are never disrupted. A token from a
// SIGKILLed engine still expires on GitHub within its short installation lifetime.

// SessionGitReadSource mints a session's read credential from the approved
// publication custody. The composition root binds it.
type SessionGitReadSource interface {
	MintSessionGitRead(ctx context.Context, tenant model.TenantID, workspace model.ID, binding string) (GitReadCredential, error)
}

// GitReadCredential is one minted installation token. Release revokes it.
type GitReadCredential struct {
	// RepoURL is the repository's https clone URL.
	RepoURL   string
	Token     string
	ExpiresAt time.Time
	Release   func(context.Context) error
}

var (
	// ErrGitReadNotApproved: the binding is not an approved repository in the
	// session's workspace.
	ErrGitReadNotApproved = errors.New("sessions: git_read binding not approved")
	// ErrGitReadUnsupported: the binding's host has no session read credential.
	ErrGitReadUnsupported = errors.New("sessions: git_read host unsupported")
)

const (
	// gitReadHostTimeout bounds the mint and the revocation, each one host call.
	gitReadHostTimeout = 30 * time.Second
	// gitReadMark names the read token where the output would have carried it.
	gitReadMark = "git_read"
	// gitReadRedactName keys the token in the output redactor; no variable has it.
	gitReadRedactName = "\x00git_read"
	// gitReadUsername is the user name GitHub takes with an installation token.
	gitReadUsername = "x-access-token"
	// gitReadFilePrefix is the temp-file prefix for session git read credentials.
	gitReadFilePrefix = "git-credential-"
	// gitReadOrphanMaxAge is the minimum age before an orphaned 0600 credential
	// file is eligible for background/opportunistic sweep (past the 1h GitHub
	// installation token lifetime, with margin so live or hand-over sessions are
	// never disrupted).
	gitReadOrphanMaxAge = 75 * time.Minute
	// gitReadSweepInterval rate-limits opportunistic stale-file sweeps per data dir.
	gitReadSweepInterval = 15 * time.Minute
	// gitReadScrubMaxBytes bounds zero-overwrite work before unlinking a credential file.
	gitReadScrubMaxBytes = 64 << 10
)

// gitReadFileOwned reports whether fi is owned by the current engine user (or true
// on platforms whose FileInfo does not carry a numeric owner). Tests may override it.
var gitReadFileOwned = defaultGitReadFileOwned

func defaultGitReadFileOwned(fi fs.FileInfo) bool {
	owned, known := dirOwnedByEngineUser(fi)
	return !known || owned
}

// gitReadLastSweep records the last opportunistic orphan-sweep timestamp (UnixNano)
// per cleaned GitReadDataDir.
var gitReadLastSweep sync.Map

// refuseGitReadFor checks a launch's git_read before anything durable.
func (m *Module) refuseGitReadFor(p CreateRunParams) error {
	if p.GitRead == "" {
		return nil
	}
	if len(p.GitRead) > 600 || !strings.Contains(p.GitRead, ":") || strings.IndexFunc(p.GitRead, unicode.IsSpace) >= 0 ||
		strings.IndexFunc(p.GitRead, unicode.IsControl) >= 0 {
		return badRequest("git_read is not a repository binding (<binding id>:<owner>/<name>)")
	}
	if !p.MayUseSecretEnv {
		return forbiddenErr("giving a session a repository read credential needs tenant administration")
	}
	if m.rt.GitRead == nil || !filepath.IsAbs(m.rt.GitReadDataDir) || strings.ContainsRune(m.rt.GitReadDataDir, '\'') {
		return &runErr{http.StatusServiceUnavailable,
			"this session names a git_read repository, and no Git-host custody is wired on this node (the launch is denied)"}
	}
	return validateGitReadEnv(p.EnvAllow)
}

// configureGitRead mints the credential for this launch, writes it for the
// child and sets git's credential helper. The release runs when runCtx ends.
func (m *Module) configureGitRead(ctx, runCtx context.Context, tenant model.TenantID, runRef string, p *CreateRunParams, spec *LaunchSpec) error {
	if p.GitRead == "" {
		return nil
	}
	if err := m.refuseGitReadFor(*p); err != nil {
		return err
	}
	// A confined launch reaches the repository's host as it reaches an approved
	// remote (session_approved_remote.go): beside its provider, with room kept for the
	// relays. One that has no room, or no provider to stand beside, could not use the
	// token, so none is minted. A launch held to no host (egress.Policy.Open) reaches it on
	// the organization's network as it is.
	if pol := spec.NetworkPolicy; pol != nil && !pol.Open && (len(pol.Providers) == 0 ||
		len(pol.Providers)+len(pol.PublicProviders)+max(len(pol.Controls), sessionRelayEndpoints) >= egress.MaxEndpoints) {
		return &runErr{http.StatusUnprocessableEntity,
			"git_read: this session's network cannot reach its Git host; no credential was minted"}
	}
	// A failure of this node or the host is logged with its cause and answered
	// 503: the caller can do nothing about it but retry or tell the operator.
	unavailable := func(what string, cause error) error {
		m.warnf("sessions: the repository read credential "+what, "run_ref", runRef, "binding", p.GitRead, "err", redactErr(cause))
		return &runErr{http.StatusServiceUnavailable, "the repository read credential " + what + "; the launch is denied"}
	}
	if runRef == "" || filepath.Base(runRef) != runRef || strings.ContainsAny(runRef, "\\'\r\n\x00") {
		return unavailable("could not be prepared", errors.New("invalid run reference"))
	}
	if err := runCtx.Err(); err != nil {
		return unavailable("could not be prepared", err)
	}
	m.maybeSweepStaleGitReadFiles(runRef)
	rec, err := m.loadRun(ctx, tenant, runRef)
	if err != nil {
		return unavailable("could not be prepared", err)
	}
	mctx, cancel := context.WithTimeout(ctx, gitReadHostTimeout)
	cred, err := m.rt.GitRead.MintSessionGitRead(mctx, tenant, model.ID(rec.String(colRunAuthzWorkspaceID)), p.GitRead)
	cancel()
	switch {
	case errors.Is(err, ErrGitReadNotApproved):
		return &runErr{http.StatusUnprocessableEntity, fmt.Sprintf(
			"git_read: %s is not an approved repository binding in this session's workspace", p.GitRead)}
	case errors.Is(err, ErrGitReadUnsupported):
		return &runErr{http.StatusUnprocessableEntity,
			"git_read: only GitHub repositories get a session read credential; a GitLab session gets none"}
	case err != nil:
		return unavailable("could not be minted", err)
	}
	var releaseOnce sync.Once
	release := func() {
		releaseOnce.Do(func() {
			if cred.Release == nil {
				return
			}
			rctx, cancel := context.WithTimeout(context.Background(), gitReadHostTimeout)
			defer cancel()
			if err := cred.Release(rctx); err != nil {
				m.warnf("sessions: the repository read credential could not be revoked; it expires on its own",
					"run_ref", runRef, "binding", p.GitRead, "expires_at", cred.ExpiresAt.UTC().Format(time.RFC3339), "err", redactErr(err))
			}
		})
	}
	if err := runCtx.Err(); err != nil {
		release()
		return unavailable("could not be prepared", err)
	}
	u, err := url.Parse(cred.RepoURL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		strings.ContainsAny(cred.RepoURL+cred.Token, "\r\n\x00") || cred.Token == "" {
		release()
		return unavailable("could not be prepared", errors.New("the custody returned a malformed credential"))
	}
	if spec.NetworkPolicy != nil && !spec.NetworkPolicy.Open {
		// A session held to no host reaches the repository on the organization's network.
		port := u.Port()
		if port == "" {
			port = "443"
		}
		widenNetwork(spec.NetworkPolicy, "https://"+net.JoinHostPort(strings.ToLower(u.Hostname()), port)+"/")
	}
	path, err := writeGitReadFile(filepath.Join(m.rt.GitReadDataDir, "run", runRef), cred.Token)
	if err != nil {
		release()
		return unavailable("could not be prepared", err)
	}
	var cleanupOnce sync.Once
	cleanup := func() {
		cleanupOnce.Do(func() {
			if rerr := removeGitReadFile(path); rerr != nil {
				m.warnf("sessions: the repository read credential file could not be removed", "run_ref", runRef, "err", redactErr(rerr))
			}
			release()
		})
	}
	context.AfterFunc(runCtx, cleanup)
	if err := runCtx.Err(); err != nil {
		cleanup()
		return unavailable("could not be prepared", err)
	}
	// git runs a "!" helper through the shell with the action as its argument; this
	// one answers only "get" (store and erase have nothing to change). Two URL keys:
	// git matches the path exactly up to ".git", and both clone forms are common.
	// Each key is first set empty, which empties the list of helpers git collected
	// for that repository: after a clone git hands the token to every helper in the
	// list, and a tool home's credential.helper=store would write it to
	// ~/.git-credentials. The session's helper is then the repository's only one.
	helper := "!f() { test \"$1\" = get && cat '" + path + "'; }; f"
	repo := strings.TrimSuffix(strings.TrimRight(cred.RepoURL, "/"), ".git")
	spec.Env = append(spec.Env,
		EnvVar{Name: "GIT_CONFIG_COUNT", Value: "4"},
		EnvVar{Name: "GIT_CONFIG_KEY_0", Value: "credential." + repo + ".helper"},
		EnvVar{Name: "GIT_CONFIG_VALUE_0", Value: ""},
		EnvVar{Name: "GIT_CONFIG_KEY_1", Value: "credential." + repo + ".helper"},
		EnvVar{Name: "GIT_CONFIG_VALUE_1", Value: helper},
		EnvVar{Name: "GIT_CONFIG_KEY_2", Value: "credential." + repo + ".git.helper"},
		EnvVar{Name: "GIT_CONFIG_VALUE_2", Value: ""},
		EnvVar{Name: "GIT_CONFIG_KEY_3", Value: "credential." + repo + ".git.helper"},
		EnvVar{Name: "GIT_CONFIG_VALUE_3", Value: helper},
	)
	spec.AllowRead(path)
	p.gitReadToken = cred.Token
	p.gitReadDetail = "git_read " + p.GitRead + " contents:read until " + cred.ExpiresAt.UTC().Format(time.RFC3339)
	return nil
}

// writeGitReadFile writes the credential in git's credential format, mode 0600.
func writeGitReadFile(dir, token string) (string, error) {
	path, err := writeRunFile(dir, gitReadFilePrefix+"*", "username="+gitReadUsername+"\npassword="+token+"\n")
	if err != nil {
		return "", err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = removeGitReadFile(path)
		return "", err
	}
	return path, nil
}

// removeGitReadFile best-effort scrubs and removes a regular credential file
// without following symlinks. Missing files succeed idempotently.
func removeGitReadFile(path string) error {
	if path == "" {
		return nil
	}
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("sessions: refusing to remove non-regular credential path %s", filepath.Base(path))
	}
	if f, oerr := os.OpenFile(path, os.O_WRONLY, 0); oerr == nil {
		if n := min(fi.Size(), int64(gitReadScrubMaxBytes)); n > 0 {
			_, _ = f.Write(make([]byte, n))
		}
		_ = f.Truncate(0)
		_ = f.Close()
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// isLiveRunRef reports whether runRef currently belongs to a live run on this module.
func (m *Module) isLiveRunRef(runRef string) bool {
	if m == nil || m.rt == nil || runRef == "" {
		return false
	}
	m.rt.mu.Lock()
	defer m.rt.mu.Unlock()
	for _, lr := range m.rt.live {
		if lr != nil && lr.runRef == runRef {
			return true
		}
	}
	return false
}

// maybeSweepStaleGitReadFiles runs a best-effort rate-limited orphan sweep so
// stale 0600 credential files past token expiry are reclaimed without disrupting
// currentRunRef or any other live session.
func (m *Module) maybeSweepStaleGitReadFiles(currentRunRef string) {
	if m == nil || m.rt == nil || !filepath.IsAbs(m.rt.GitReadDataDir) {
		return
	}
	dir := filepath.Clean(m.rt.GitReadDataDir)
	now := m.now()
	if prev, ok := gitReadLastSweep.Load(dir); ok {
		if last, ok := prev.(int64); ok && now.Sub(time.Unix(0, last)) < gitReadSweepInterval {
			return
		}
	}
	gitReadLastSweep.Store(dir, now.UnixNano())
	removed, err := sweepStaleGitReadFilesIn(dir, gitReadOrphanMaxAge, now, func(ref string) bool {
		return ref == currentRunRef || m.isLiveRunRef(ref)
	})
	if err != nil {
		m.warnf("sessions: opportunistic stale git_read credential sweep encountered an error", "err", redactErr(err))
	}
	if removed > 0 && m.log != nil {
		m.log.Info("sessions: removed stale git_read credential files", "files", removed)
	}
}

// sweepStaleGitReadFilesIn sweeps orphaned 0600 git-credential-* files under
// <dataDir>/run/<run_ref> older than maxAge. It enforces root, run-dir name,
// active-run, prefix, regular-file (no symlink), 0600-mode, ownership, and age
// guards so active sessions and unrelated files are never disrupted.
func sweepStaleGitReadFilesIn(dataDir string, maxAge time.Duration, now time.Time, isActive func(runRef string) bool) (int, error) {
	if !filepath.IsAbs(dataDir) {
		return 0, nil
	}
	if maxAge < 0 {
		maxAge = gitReadOrphanMaxAge
	}
	root := filepath.Join(filepath.Clean(dataDir), "run")
	rootInfo, err := os.Lstat(root)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if !rootInfo.IsDir() {
		return 0, fmt.Errorf("sessions: %s is not a directory; skipping git_read sweep", root)
	}
	if !gitReadFileOwned(rootInfo) {
		return 0, fmt.Errorf("sessions: %s is not owned by the engine user; skipping git_read sweep", root)
	}
	runEntries, err := os.ReadDir(root)
	if err != nil {
		return 0, err
	}
	removed := 0
	var errs []error
	for _, re := range runEntries {
		if !re.IsDir() || !runDirName(re.Name()) {
			continue
		}
		if isActive != nil && isActive(re.Name()) {
			continue
		}
		runDir := filepath.Join(root, re.Name())
		files, rerr := os.ReadDir(runDir)
		if rerr != nil {
			if !errors.Is(rerr, fs.ErrNotExist) {
				errs = append(errs, rerr)
			}
			continue
		}
		removedHere := 0
		keptOther := false
		for _, fe := range files {
			if !strings.HasPrefix(fe.Name(), gitReadFilePrefix) {
				keptOther = true
				continue
			}
			filePath := filepath.Join(runDir, fe.Name())
			fi, lerr := os.Lstat(filePath)
			if lerr != nil {
				if !errors.Is(lerr, fs.ErrNotExist) {
					errs = append(errs, lerr)
					keptOther = true
				}
				continue
			}
			if !fi.Mode().IsRegular() || fi.Mode().Perm() != 0o600 || !gitReadFileOwned(fi) {
				keptOther = true
				continue
			}
			if maxAge > 0 && now.Sub(fi.ModTime()) < maxAge {
				keptOther = true
				continue
			}
			if rerr := removeGitReadFile(filePath); rerr != nil {
				errs = append(errs, rerr)
				keptOther = true
				continue
			}
			removed++
			removedHere++
		}
		if removedHere > 0 && !keptOther {
			// Best-effort cleanup of a now-empty crashed run directory.
			_ = os.Remove(runDir)
		}
	}
	return removed, errors.Join(errs...)
}

// outputRedactor withholds the run's vault secret values, its repository read
// token, its package registry tokens, the stand-in and the value of each granted secret
// the server adds, and the session token of a provider key the
// server holds (with that key) from the output the plane stores and streams: the read
// token, and the Basic authorization git sends with it (visible in git's curl traces).
func (p CreateRunParams) outputRedactor() *secretRedactor {
	refs, values := slices.Clone(p.SecretEnv), slices.Clone(p.secretEnvValues)
	if p.gitReadToken != "" {
		basic := base64.StdEncoding.EncodeToString([]byte(gitReadUsername + ":" + p.gitReadToken))
		refs = append(refs, SecretEnvRef{Env: gitReadRedactName, Secret: gitReadMark})
		values = append(values, EnvVar{Name: gitReadRedactName, Value: p.gitReadToken}, EnvVar{Name: gitReadRedactName, Value: basic})
	}
	for _, token := range p.registryTokens {
		refs = append(refs, SecretEnvRef{Env: token.Name, Secret: token.Name})
		values = append(values, token)
	}
	// The values a managed credential's helper holds, in case a remote service echoes one.
	for _, value := range p.credentialWithhold {
		refs = append(refs, SecretEnvRef{Env: credentialRedactName, Secret: credentialMark})
		values = append(values, EnvVar{Name: credentialRedactName, Value: value})
	}
	// The stand-in of each granted secret the server adds, and its value in case the
	// service's answer repeats it (session_secret_door.go).
	doorRefs, doorValues := p.secretDoors.withheld()
	refs, values = append(refs, doorRefs...), append(values, doorValues...)
	// The session's token in place of a provider key, and the key, in case an answer echoes it.
	for _, value := range p.providerWithhold {
		refs = append(refs, SecretEnvRef{Env: providerKeyRedactName, Secret: providerKeyMark})
		values = append(values, EnvVar{Name: providerKeyRedactName, Value: value})
	}
	return newSecretRedactor(refs, values)
}
