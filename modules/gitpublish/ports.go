// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package gitpublish

import (
	"context"
	"errors"
	"os"
	"time"

	gp "github.com/olivaresai/olivares/connectors/gitpublish"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Caller is the authenticated request principal and its single resolved
// tenant. Nothing in it comes from a request body.
type Caller struct {
	Principal auth.Principal
	Tenant    model.TenantID
}

// Question is one authorization question over a STORED target.
type Question struct {
	Permission auth.Permission
	Action     auth.CedarAction
	MinimumAAL int
	Target     model.ID
	Workspace  model.ID
}

// Subject is who acts, as the exact credential names it.
type Subject struct {
	Actor         string
	ActorKind     string
	UserID        model.ID
	AgentIdentity string
}

// SubjectOf derives the subject from a principal.
func SubjectOf(p auth.Principal) Subject {
	return Subject{Actor: p.Actor(), ActorKind: p.ActorKind(), UserID: p.UserID, AgentIdentity: p.AgentIdentity}
}

// View runs fn read-only in the caller's tenant.
type View func(ctx context.Context, fn func(store.Scope) error) error

// Authority is the one authorization model: the existing exact-credential
// reconstruction and the composed route authorizer.
type Authority interface {
	// Admit is A1: rebuild the caller from its exact credential and authorize
	// q. It returns auth.ErrStepUpRequired, auth.ErrScopedGrantRequired,
	// auth.ErrRouteDenied or an undecided error unchanged.
	Admit(ctx context.Context, p auth.Principal, tenant model.TenantID, q Question) (Admission, error)
}

// Admission is the retained result of A1.
type Admission interface {
	Subject() Subject
	// Lock pins the admitted authority on the claim transaction (W1).
	Lock(ctx context.Context, sc store.Scope, now time.Time) error
	// Recheck is A4: the last local validation before dispatch.
	Recheck(ctx context.Context, view View, now time.Time) error
}

// ErrBindingNotApproved: the binding is not approved in this scope.
var ErrBindingNotApproved = errors.New("gitpublish: binding not approved in this scope")

// CredentialBinding is an approved host credential, selected by id in the
// caller's permitted scope. It never carries the secret.
type CredentialBinding struct {
	ID            string
	Version       int64
	Host          string // github | gitlab | git
	AllowedOwners []string
}

// RepositoryBinding is an approved, server-provisioned repository: the
// immutable host repository identity and the engine-owned managed repository
// the push runs from. LocalPath never leaves the module.
type RepositoryBinding struct {
	ID        string
	Version   int64
	RepoID    string
	Owner     string
	Name      string
	LocalPath string
}

// WebBaseResolver is an additive custody capability for API-backed hosts. A
// comment carrying a PR link requires it; existing custody implementations and
// positional RepositoryBinding literals remain compatible.
type WebBaseResolver interface {
	RepositoryWebBase(ctx context.Context, tenant model.TenantID, workspace model.ID, id string) (string, error)
}

// RepositoryNamer is an additive custody capability: the approved repository a
// target publishes to, owner/name or the path of a plain Git remote, read
// without creating the server repository.
type RepositoryNamer interface {
	RepositoryName(ctx context.Context, tenant model.TenantID, workspace model.ID, id string) (string, error)
}

// RepositoryReader is an additive custody capability: the approved repository
// binding as RepositoryBinding resolves it, without creating the server
// repository, for a read that writes nothing. Without it such a read refuses.
type RepositoryReader interface {
	ReadRepositoryBinding(ctx context.Context, tenant model.TenantID, workspace model.ID, id string) (RepositoryBinding, error)
}

// BindingLister is an additive custody capability: the credential bindings
// approved for a workspace, each with the repository bindings a target may pair
// with it, so an administrator picks them instead of typing ids. It names no
// secret, endpoint or server path, and it creates nothing.
type BindingLister interface {
	ListBindings(ctx context.Context, tenant model.TenantID, workspace model.ID) ([]ApprovedBinding, error)
}

// ApprovedBinding is one approved credential binding as a target create takes
// it: its id, the roster row's name, its host kind and owner, and the repository
// bindings inside that owner.
type ApprovedBinding struct {
	ID           string
	Name         string
	Host         string
	Owner        string
	Repositories []ApprovedRepository
}

// ApprovedRepository is one repository binding of an ApprovedBinding: the id a
// target create takes and the repository path it publishes to.
type ApprovedRepository struct {
	ID         string
	Repository string
}

// Custody is the composition root's custody seam. It selects approved
// bindings in the caller's permitted scope and opens the host adapter with
// the binding's own credential; no request supplies a secret reference, an
// endpoint or a path.
type Custody interface {
	CredentialBinding(ctx context.Context, tenant model.TenantID, workspace model.ID, id string) (CredentialBinding, error)
	RepositoryBinding(ctx context.Context, tenant model.TenantID, workspace model.ID, id string) (RepositoryBinding, error)
	OpenHost(ctx context.Context, tenant model.TenantID, cb CredentialBinding, rb RepositoryBinding) (gp.Host, error)
}

// Git is the closed git executor (connectors/gitpublish.Executor).
type Git interface {
	CommitTree(ctx context.Context, repo, commit string) (string, error)
	// PathsChanged reports whether any CI-configuration path differs.
	PathsChanged(ctx context.Context, repo, from, to string, paths []string) (bool, error)
	// ChangedPaths lists the paths of the commit to: those it adds since the
	// merge base with from and any other that merging it into from changes, or,
	// without sinceMergeBase, every path whose content differs between from and to.
	ChangedPaths(ctx context.Context, repo, from, to string, sinceMergeBase bool) ([]string, error)
	// ReplayedPaths lists every path that writing the commits of to again on
	// from, one after another as a rebase does, can change in from.
	ReplayedPaths(ctx context.Context, repo, from, to string) ([]string, error)
	Push(ctx context.Context, r gp.PushRequest) (gp.Result, error)
	// RemoteHeads lists what every branch and tag of the remote names.
	RemoteHeads(ctx context.Context, r gp.RemoteRef) ([]string, error)
	// Fetch feeds commit from a session folder into the server repository.
	Fetch(ctx context.Context, repo, source, commit string) error
}

// SecretScanner finds the credentials that a push of commit, in the repository repo, sends to a
// remote whose branches and tags name published: in every commit the remote does not have,
// oldest first. With published nil it reads commit alone. An error is no clean result.
type SecretScanner func(ctx context.Context, repo, commit string, published []string) ([]FoundSecret, error)

// FoundSecret is where a commit adds what looks like a credential.
type FoundSecret struct {
	Path string
	// Commit is the commit that adds it. The module leaves it "" for the published commit
	// itself: a person amends that one, and rewrites an earlier one.
	Commit string
}

// SessionFolders resolves the folder a session run worked in, and asks the
// sessions module's owner rule of a caller, confined to the target's workspace;
// the composition root binds the sessions module. A run that is absent or
// foreign, has no recorded folder for ReadRunWorkspacePath, or is another
// person's the caller does not reach under that rule (ReachesRun) is
// store.ErrNotFound. ReachesRun answers the run's launcher, zero for a run no
// person launched, and asks admitsRunAdmin only of a caller who is not it.
type SessionFolders interface {
	ReadRunWorkspacePath(ctx context.Context, tenant model.TenantID, workspace model.ID, run string) (string, error)
	ReachesRun(ctx context.Context, tenant model.TenantID, workspace model.ID, run string, person model.ID, admitsRunAdmin func(context.Context) (bool, error)) (model.ID, error)
}

// HeldSessionFolders is what a session folder reader may also offer: the Git directory of
// the repository a run worked in, held since the run's folder was judged, so the fetch
// reads that repository and not what the folder's name leads to afterwards. The caller
// closes it. It answers store.ErrNotFound as ReadRunWorkspacePath does, and nil with no
// error for a folder whose repository does not lie in it (a folder that is itself a linked
// worktree): the fetch then reads the layout by the folder's path.
type HeldSessionFolders interface {
	OpenRunRepository(ctx context.Context, tenant model.TenantID, workspace model.ID, run string) (*os.Root, error)
}

// HeldFetcher is what a Git port may also offer: Fetch from a session repository the
// caller holds.
type HeldFetcher interface {
	FetchHeld(ctx context.Context, repo string, common *os.Root, commit string) error
}

// PrincipalResolver rebuilds a principal from its exact credential
// reference. *auth.Authenticator implements it.
type PrincipalResolver interface {
	ResolvePrincipalScope(ctx context.Context, ref auth.PrincipalRef, tenant model.TenantID) (auth.Principal, error)
}

// SessionWork commits the changes of a session run's folder as the caller and
// names the branch, commit and tree to publish; the composition root binds the
// sessions module. A run outside the workspace is store.ErrNotFound; a folder
// on no branch, with no commit or that refuses the commit answers
// gp.ErrNoBranch, gp.ErrNoCommit or gp.ErrLocalInput.
type SessionWork interface {
	CommitRun(ctx context.Context, p auth.Principal, tenant model.TenantID, workspace model.ID, run, message string) (gp.LocalHead, error)
}

// The answers of ShipGate.
const (
	GateGranted = "granted"
	GatePending = "pending"
	GateDenied  = "denied"
)

// GateRequest is the publication about to be made, as a person reviews it: the
// governed action ("gitpublish." and the effect) and target, a plan hash that
// binds the exact request (for a push, the ref, commit and tree) to who asks
// for it, and the person who asks. ConsumerID is the operation id (a ship's
// own), so a retry of one publication re-obtains its grant and a second one
// never spends it.
type GateRequest struct {
	Action, SubjectKind, SubjectRef, PlanHash string
	Reason, RequestedBy, ConsumerID           string
	RequireApproval                           bool // credentials require a person even without a tenant policy
	// SessionRef names the session run a publication to a folder's own remote comes
	// from: the approval is that session's request, decided by its launcher unless a
	// policy names others. Empty for a target an administrator wrote.
	SessionRef string
	// LaunchedBy is the audit actor of the person who launched the session the
	// publication comes from, when one is known: a policy may require that someone
	// else approves.
	LaunchedBy string
	// Changes lists the paths the publication changes on the host. The gate asks it
	// only when a policy decides by them. Its error is the publication's own refusal,
	// and the gate returns it: a change nobody could read is never published for want
	// of a policy that names it.
	Changes func(context.Context) ([]string, error)
}

// GateDecision is the tenant's approval policy and its people's answer. Ref
// names the approval a pending or denied answer concerns.
type GateDecision struct {
	Ref, State string
}

// ShipGate is the approval policy's door before every publication: a ship's
// push and each push, pull request, merge and issue comment. With no policy
// asking for review it grants at once; otherwise it opens (or finds) the
// approval for exactly this plan and grants only an approved one, spent once.
// Any error is a refusal: nothing is pushed when the policy cannot be read.
type ShipGate interface {
	Authorize(ctx context.Context, tenant model.TenantID, r GateRequest) (GateDecision, error)
}
