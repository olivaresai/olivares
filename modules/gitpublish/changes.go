// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package gitpublish

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"

	gp "github.com/olivaresai/olivares/connectors/gitpublish"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// hostBaseHead is the commit the host reports for a branch. A failed or
// absent read refuses; it is never taken as "no base".
func hostBaseHead(ctx context.Context, host gp.Host, tok gp.Token, base string) (string, *Error) {
	o, err := host.Ref(ctx, tok, base)
	if err != nil {
		return "", incomplete(err)
	}
	if o.State != gp.RefPresent {
		return "", incomplete(fmt.Errorf("the host does not show base %q", base))
	}
	return o.SHA, nil
}

// pushBase is the commit a push is compared with: the lease it names, else the
// head of the target's first merge base.
func pushBase(ctx context.Context, host gp.Host, tok gp.Token, tg Target, s spec) (string, *Error) {
	if s.req.ExpectedOld != "" {
		return s.req.ExpectedOld, nil
	}
	if len(tg.MergeBases) == 0 {
		return "", mismatched("The publication target names no merge base, so there is no branch to compare this push with. Ask an administrator to add the branch it will be merged into, such as main, to the target's merge bases in the console under Git publication, then publish again.")
	}
	return hostBaseHead(ctx, host, tok, tg.MergeBases[0])
}

// checkCommit refuses a request whose commit the managed repository does not hold, or whose
// tree is not that commit's.
func (m *Module) checkCommit(ctx context.Context, rb RepositoryBinding, req Requested) *Error {
	commit := shortSHA(req.Commit)
	tree, err := m.opts.Git.CommitTree(ctx, rb.LocalPath, req.Commit)
	switch {
	case err != nil:
		return mismatched("Commit %s could not be read from the repository this server publishes from. Push it from the session whose folder has it, naming that session's run (session_run).", commit)
	case req.Tree != "" && tree != req.Tree:
		return mismatched("The tree that the request names is not the tree of commit %s. Publish again with the commit's own tree (git rev-parse %s^{tree}).", commit, commit)
	}
	return nil
}

// mismatch is the refusal of a change that could not be compared with from, a commit the
// host reported: when the managed repository lacks from, the host's branch moved on
// without this folder, and the answer names the branch and the way out. A merge brings no
// commit from a folder, so the managed repository may lack its pull request's head too.
func (m *Module) mismatch(ctx context.Context, rb RepositoryBinding, tg Target, s spec, from string) *Error {
	lacks := func(commit string) bool {
		_, err := m.opts.Git.CommitTree(ctx, rb.LocalPath, commit)
		return errors.Is(err, gp.ErrContent)
	}
	if lacks(from) || (s.effect == effectMerge && lacks(s.req.ExpectedHead)) {
		switch {
		case s.effect == effectMerge:
			return mismatched("The repository this server publishes from does not have the latest commit of the pull request or of the branch it goes into, so what the merge would change cannot be compared. In the folder of the session that made the change, fetch and merge that branch and ship again; then merge the pull request's new commit.")
		case s.effect == effectPullRequest:
			return notInFolder(s.req.Base, true)
		case s.effect == effectPush && s.req.ExpectedOld != "":
			return notInFolder(s.branch, false)
		case s.effect == effectPush && len(tg.MergeBases) > 0:
			return notInFolder(tg.MergeBases[0], true)
		}
	}
	return mismatched("The files of this change could not be compared with those on the Git host: it may change too many at once. Publish again; if the answer is the same, publish the change in smaller parts.")
}

// PushChanges lists the paths the commit of a push would change on the host,
// before anyone is asked to approve it. The caller is the session's launcher
// and workspace the session's: the same target, authority, ref rules and
// session feed as the push itself, and the same base it is compared with. It
// reads the host with an observation capability and publishes nothing; like the
// publish, it first feeds the session's commit into the managed repository.
func (m *Module) PushChanges(ctx context.Context, c Caller, workspace model.ID, in PushInput) ([]string, error) {
	if e := in.check(); e != nil {
		return nil, e
	}
	r, err := m.read(ctx, c, workspace, pushSpec(in))
	return r.paths, err
}

// PullRequestChanges lists the paths a pull request would bring into its base:
// those of its head commit since the base's head. Same checks as PushChanges.
func (m *Module) PullRequestChanges(ctx context.Context, c Caller, workspace model.ID, in PullRequestInput) ([]string, error) {
	if e := in.check(); e != nil {
		return nil, e
	}
	r, err := m.read(ctx, c, workspace, pullRequestSpec(in))
	return r.paths, err
}

// CheckPush refuses a push that gives a credential, before anyone is asked to approve it: who
// decides reads what the request says, and an approval lets out no more than that. The caller
// and workspace are as in PushChanges.
func (m *Module) CheckPush(ctx context.Context, c Caller, workspace model.ID, in PushInput) error {
	if e := in.check(); e != nil {
		return e
	}
	return m.check(ctx, c, workspace, pushSpec(in))
}

// CheckPullRequest is CheckPush for a pull request. Its commit is on the host already, so it is
// read alone.
func (m *Module) CheckPullRequest(ctx context.Context, c Caller, workspace model.ID, in PullRequestInput) error {
	if e := in.check(); e != nil {
		return e
	}
	return m.check(ctx, c, workspace, pullRequestSpec(in))
}

func (m *Module) check(ctx context.Context, c Caller, workspace model.ID, s spec) error {
	actx, cancel := m.admissionContext(ctx)
	defer cancel()
	tg, cb, rb, err := m.source(actx, c, workspace, &s)
	if err != nil {
		return err
	}
	var published []string
	if s.effect == effectPush {
		use := auth.SecretUse{Kind: auth.SecretUsePublish, Person: c.Principal.UserID, Session: s.session}
		if published, err = m.published(ctx, auth.WithSecretUse(actx, use), c, tg, cb, rb); err != nil {
			return err
		}
	}
	secrets, err := m.findSecrets(actx, rb.LocalPath, s.req.Commit, published)
	if err != nil {
		return err
	}
	if len(secrets) > 0 {
		return secretDetected(secrets)
	}
	return nil
}

// publicationRead is what the shared read learned: the paths the commit would
// change on the host; for a push, the commit the host holds for the branch ("" when it holds
// none or hides it); and for a ship, what the remote has already (remoteHeads).
type publicationRead struct {
	paths     []string
	tip       string
	published []string
}

// admitted loads the stored target and asks A1 the effect's question as the
// caller, before anything is read or written. A zero workspace accepts the
// target's own; a session reads only its own workspace's targets.
func (m *Module) admitted(actx context.Context, c Caller, workspace, target model.ID, perm auth.Permission, action auth.CedarAction) (Target, error) {
	if !m.wired() {
		return Target{}, errUnavailable
	}
	if c.Principal.SessionIdentity != "" || c.Principal.SessionRunRef != "" {
		return Target{}, errRuntimeCredential
	}
	if target.IsZero() {
		return Target{}, errInvalid
	}
	var tg Target
	if err := m.data.View(actx, c.Tenant, func(sc store.Scope) error {
		var err error
		tg, err = loadTarget(actx, sc, target)
		return err
	}); err != nil {
		return Target{}, storeError(err)
	}
	if !workspace.IsZero() && tg.Workspace != workspace {
		return Target{}, errNotFound
	}
	if _, err := m.opts.Authority.Admit(actx, c.Principal, c.Tenant, Question{Permission: perm, Action: action, Target: tg.ID, Workspace: tg.Workspace}); err != nil {
		return Target{}, authError(err)
	}
	return tg, nil
}

// source is the shared start of a read before the approval: admission as the
// publish would ask it, the target's rules, then the commit in the managed
// repository.
func (m *Module) source(actx context.Context, c Caller, workspace model.ID, s *spec) (Target, CredentialBinding, RepositoryBinding, error) {
	refused := func(err error) (Target, CredentialBinding, RepositoryBinding, error) {
		return Target{}, CredentialBinding{}, RepositoryBinding{}, err
	}
	tg, err := m.admitted(actx, c, workspace, s.target, s.perm, s.action)
	if err != nil {
		return refused(err)
	}
	if s.proposal.CredentialBinding != "" && tg.CredentialBinding != s.proposal.CredentialBinding {
		return refused(errIdentityMismatch) // as publish: no other identity's credential is opened
	}
	cb, rb, e := m.bindings(actx, c.Tenant, tg.Workspace, tg.CredentialBinding, tg.RepositoryBinding)
	if e != nil {
		return refused(e)
	}
	s.capabilities = gp.TargetCapabilitiesFor(cb.Host)
	if !s.capabilities.Supports(s.host, s.req.Method) {
		return refused(errUnsupported)
	}
	if e := targetRules(tg, *s); e != nil {
		return refused(e)
	}
	if _, e := m.feed(actx, c, tg, rb, *s); e != nil {
		return refused(e)
	}
	// What a person is asked to approve is refused here as the publish would:
	// the commit is in the repository and has the tree the proposal names.
	if e := m.checkCommit(actx, rb, s.req); e != nil {
		return refused(e)
	}
	return tg, cb, rb, nil
}

// read is the paths between the base and the commit, and for a push what the
// host holds.
func (m *Module) read(ctx context.Context, c Caller, workspace model.ID, s spec) (publicationRead, error) {
	actx, cancel := m.admissionContext(ctx)
	defer cancel()
	tg, cb, rb, err := m.source(actx, c, workspace, &s)
	if err != nil {
		return publicationRead{}, err
	}
	host, err := m.opts.Custody.OpenHost(actx, c.Tenant, cb, rb)
	if err != nil {
		return publicationRead{}, refuse("host_unavailable", http.StatusBadGateway)
	}
	tok, err := host.Mint(actx, gp.EffectObserve)
	if err != nil {
		return publicationRead{}, refuse("host_unavailable", http.StatusBadGateway)
	}
	rel := &releaser{host: host, tok: tok}
	defer rel.release(ctx) // a panic still releases; release runs once
	out := publicationRead{}
	var rerr error
	out.paths, rerr = m.readChangedPaths(actx, host, tok, tg, rb, s)
	if rerr == nil && s.effect == effectPush {
		out.tip, rerr = hostTip(actx, host, tok, s.branch)
	}
	if rerr == nil && s.ship != "" {
		out.published, rerr = m.remoteHeads(actx, host, tok)
	}
	// A capability that could not be released is as refused as a read that
	// failed: the answer would otherwise leave a live token behind unrecorded.
	released := rel.release(ctx)
	if rerr != nil {
		if e, ok := rerr.(*Error); ok {
			m.lookupFailed(tg.ID, e)
		}
		return publicationRead{}, rerr
	}
	if released != "" {
		return publicationRead{}, refuse("host_unavailable", http.StatusBadGateway)
	}
	return out, nil
}

// hostTip is the commit the host holds for a branch. A branch the host does not
// show is "": the lease then requires it absent, and git refuses a push to one
// that was only hidden.
func hostTip(ctx context.Context, host gp.Host, tok gp.Token, branch string) (string, error) {
	o, err := host.Ref(ctx, tok, branch)
	if err != nil {
		return "", incomplete(err)
	}
	if o.State == gp.RefPresent {
		return o.SHA, nil
	}
	return "", nil
}

func (m *Module) readChangedPaths(ctx context.Context, host gp.Host, tok gp.Token, tg Target, rb RepositoryBinding, s spec) ([]string, error) {
	var from string
	var e *Error
	if s.effect == effectPush {
		from, e = pushBase(ctx, host, tok, tg, s)
	} else {
		from, e = hostBaseHead(ctx, host, tok, s.req.Base)
	}
	if e != nil {
		return nil, e
	}
	// A push that names a lease moves a branch from that commit: what only the
	// old tip had goes away, so every path that differs counts. Otherwise the
	// change is what merging the commit into the base brings.
	leased := s.effect == effectPush && s.req.ExpectedOld != ""
	paths, err := m.opts.Git.ChangedPaths(ctx, rb.LocalPath, from, s.req.Commit, !leased)
	if err == nil && s.req.Method == "rebase" {
		// A rebase writes each of its commits, not only what they add up to.
		var each []string
		each, err = m.opts.Git.ReplayedPaths(ctx, rb.LocalPath, from, s.req.Commit)
		paths = bothPaths(paths, each)
	}
	switch {
	case errors.Is(err, gp.ErrContent):
		return nil, m.mismatch(ctx, rb, tg, s, from)
	case err != nil:
		return nil, refuse("session_source_unavailable", http.StatusServiceUnavailable)
	}
	return paths, nil
}

// remoteHeads is what the remote's branches and tags name, as the remote itself answers: taken
// from a caller, it could leave out of the scan a commit that is not published.
func (m *Module) remoteHeads(ctx context.Context, host gp.Host, tok gp.Token) ([]string, error) {
	var r gp.RemoteRef
	if r.URL, r.Scheme, r.Header = host.PushTarget(tok); r.Scheme == "ssh" {
		r.Key = tok.Value() // the binding's own key, as in dispatch
	}
	heads, err := m.opts.Git.RemoteHeads(ctx, r)
	if err != nil {
		return nil, incomplete(err)
	}
	return heads, nil
}

// published reads what the remote has already, with a capability that only observes: the one
// that writes is not opened before the publication is approved. actx names who the credential
// is opened for.
func (m *Module) published(ctx, actx context.Context, c Caller, tg Target, cb CredentialBinding, rb RepositoryBinding) ([]string, error) {
	return m.observed(ctx, actx, c, tg, cb, rb, func(host gp.Host, tok gp.Token) ([]string, error) {
		return m.remoteHeads(actx, host, tok)
	})
}

// findSecrets is everything the scan found, each file of a commit once. It refuses an unavailable
// scan, never substituting a clean result.
func (m *Module) findSecrets(ctx context.Context, repo, commit string, published []string) ([]FoundSecret, error) {
	if m.opts.ScanSecrets == nil {
		return nil, refuse("secret_scan_unavailable", http.StatusServiceUnavailable)
	}
	found, err := m.opts.ScanSecrets(ctx, repo, commit, published)
	if err != nil {
		return nil, refuse("secret_scan_unavailable", http.StatusServiceUnavailable)
	}
	for i := range found {
		if found[i].Commit == commit {
			found[i].Commit = ""
		}
	}
	return slices.Compact(found), nil // a large file is read in pieces
}
