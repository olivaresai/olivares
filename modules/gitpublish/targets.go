// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package gitpublish

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	gp "github.com/olivaresai/olivares/connectors/gitpublish"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// TargetInput creates a target. It selects approved bindings by id; it
// carries no secret reference, endpoint, installation id or path.
type TargetInput struct {
	Workspace         model.ID
	CredentialBinding string
	RepositoryBinding string
	PushPrefix        string
	MergeBases        []string
}

// TargetUpdate edits a target under optimistic concurrency. Empty binding ids
// keep the current ones.
type TargetUpdate struct {
	ExpectedVersion   int64
	CredentialBinding string
	RepositoryBinding string
	PushPrefix        string
	MergeBases        []string
}

var branchRe = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)

func validBranch(b string) bool {
	return b != "" && branchRe.MatchString(b) && !strings.Contains(b, "..") && !strings.HasPrefix(b, "/") &&
		!strings.HasSuffix(b, "/") && !strings.HasSuffix(b, ".lock") && !strings.Contains(b, "//")
}

func validPrefix(p string) bool {
	return strings.HasSuffix(p, "/") && validBranch(strings.TrimSuffix(p, "/"))
}

// bindings selects the approved credential and repository bindings of tg in
// its workspace and checks the repository is inside the credential's owners.
func (m *Module) bindings(ctx context.Context, tenant model.TenantID, workspace model.ID, cbID, rbID string) (CredentialBinding, RepositoryBinding, *Error) {
	return m.resolveBindings(ctx, tenant, workspace, cbID, rbID, m.opts.Custody.RepositoryBinding)
}

// resolveBindings is bindings with the repository resolved by repository: the
// custody's own, or its read that creates no server repository.
func (m *Module) resolveBindings(ctx context.Context, tenant model.TenantID, workspace model.ID, cbID, rbID string,
	repository func(context.Context, model.TenantID, model.ID, string) (RepositoryBinding, error)) (CredentialBinding, RepositoryBinding, *Error) {
	cb, err := m.opts.Custody.CredentialBinding(ctx, tenant, workspace, cbID)
	if err != nil {
		if errors.Is(err, ErrBindingNotApproved) {
			return cb, RepositoryBinding{}, refuse("binding_not_approved", http.StatusUnprocessableEntity)
		}
		return cb, RepositoryBinding{}, errUnavailable
	}
	rb, err := repository(ctx, tenant, workspace, rbID)
	if err != nil {
		if errors.Is(err, ErrBindingNotApproved) {
			return cb, rb, refuse("binding_not_approved", http.StatusUnprocessableEntity)
		}
		return cb, rb, errUnavailable
	}
	for _, o := range cb.AllowedOwners {
		if strings.EqualFold(o, rb.Owner) {
			return cb, rb, nil
		}
	}
	return cb, rb, refuse("repository_outside_binding", http.StatusUnprocessableEntity)
}

func (m *Module) admitTarget(ctx context.Context, c Caller, target, workspace model.ID) (Admission, *Error) {
	adm, err := m.opts.Authority.Admit(ctx, c.Principal, c.Tenant, Question{
		Permission: permTargetAdmin, Action: actionTarget, MinimumAAL: auth.AAL3, Target: target, Workspace: workspace,
	})
	if err != nil {
		return nil, authError(err)
	}
	return adm, nil
}

// prefixOverlapsBase reports whether a push prefix would let a push land on
// a merge base.
func prefixOverlapsBase(prefix string, bases []string) bool {
	for _, b := range bases {
		if strings.HasPrefix(b, prefix) {
			return true
		}
	}
	return false
}

// targetFieldsProblem names the first missing or wrong field of a target's
// push prefix and merge bases, or is nil when both are valid.
func targetFieldsProblem(prefix string, bases []string) *Error {
	switch {
	case prefix == "":
		return invalidField("push_prefix", "is required: the branch prefix pushes stay under, ending in a slash, such as olivares/")
	case !validPrefix(prefix):
		return invalidField("push_prefix", "must be a branch name ending in a slash, such as olivares/")
	case len(bases) > 16:
		return invalidField("merge_bases", "holds at most 16 branches")
	}
	for _, b := range bases {
		if !validBranch(b) || strings.Contains(b, ",") {
			return invalidField("merge_bases", "must hold branch names, such as main")
		}
	}
	return nil
}

// targetInputProblem names the first missing or wrong field of a new target, or
// is nil when the input is complete.
func targetInputProblem(in TargetInput) *Error {
	switch {
	case in.Workspace.IsZero():
		return invalidField("workspace_id", "is required: the workspace the target belongs to")
	case in.CredentialBinding == "":
		return invalidField("credential_binding_id", "is required: an approved credential binding of that workspace")
	case in.RepositoryBinding == "":
		return invalidField("repository_binding_id", "is required: an approved repository binding of that workspace")
	}
	return targetFieldsProblem(in.PushPrefix, in.MergeBases)
}

// CreateTarget records an approved target (target:admin, AAL3).
func (m *Module) CreateTarget(ctx context.Context, c Caller, in TargetInput) (Target, error) {
	if !m.wired() {
		return Target{}, errUnavailable
	}
	if e := targetInputProblem(in); e != nil {
		return Target{}, e
	}
	// A folder's binding is its registrar's: only the folder's own target names it.
	if strings.HasPrefix(in.CredentialBinding, FolderBindingPrefix) || strings.HasPrefix(in.RepositoryBinding, FolderBindingPrefix) {
		return Target{}, errFolderTarget
	}
	if prefixOverlapsBase(in.PushPrefix, in.MergeBases) {
		return Target{}, refuse("push_prefix_overlaps_base", http.StatusUnprocessableEntity)
	}
	actx, cancel := m.admissionContext(ctx)
	defer cancel()
	adm, e := m.admitTarget(actx, c, "", in.Workspace)
	if e != nil {
		return Target{}, e
	}
	if _, _, e := m.bindings(actx, c.Tenant, in.Workspace, in.CredentialBinding, in.RepositoryBinding); e != nil {
		return Target{}, e
	}
	var out Target
	err := m.data.Mutate(actx, c.Tenant, func(sc store.Scope) error {
		now, err := txNow(actx, sc)
		if err != nil {
			return err
		}
		if err := adm.Lock(actx, sc, now); err != nil {
			return err
		}
		repo, err := sc.Ext(kindTarget)
		if err != nil {
			return err
		}
		rec, err := repo.Create(actx, model.Record{
			"workspace_id": in.Workspace.String(), "credential_binding": in.CredentialBinding, "repository_binding": in.RepositoryBinding,
			"push_prefix": in.PushPrefix, "merge_bases": strings.Join(in.MergeBases, ","), "created_by": adm.Subject().Actor,
		})
		if err != nil {
			return err
		}
		out = targetFrom(rec)
		return appendAudit(actx, sc, adm.Subject().Actor, adm.Subject().ActorKind, "gitpublish.target.created", kindTarget, out.ID, targetMeta(out))
	})
	if err != nil {
		return Target{}, storeError(err)
	}
	return out, nil
}

// UpdateTarget edits a target (target:admin, AAL3). Every edit bumps the
// version, so an intent admitted on the old version refuses at A4.
func (m *Module) UpdateTarget(ctx context.Context, c Caller, id model.ID, up TargetUpdate) (Target, error) {
	if !m.wired() {
		return Target{}, errUnavailable
	}
	if e := targetFieldsProblem(up.PushPrefix, up.MergeBases); e != nil {
		return Target{}, e
	}
	if prefixOverlapsBase(up.PushPrefix, up.MergeBases) {
		return Target{}, refuse("push_prefix_overlaps_base", http.StatusUnprocessableEntity)
	}
	actx, cancel := m.admissionContext(ctx)
	defer cancel()
	var cur Target
	if err := m.data.View(actx, c.Tenant, func(sc store.Scope) error {
		var err error
		cur, err = loadTarget(actx, sc, id)
		return err
	}); err != nil {
		return Target{}, storeError(err)
	}
	adm, e := m.admitTarget(actx, c, cur.ID, cur.Workspace)
	if e != nil {
		return Target{}, e
	}
	// A folder's target follows the folder's remote, which its registrar sets.
	if !cur.Folder.IsZero() || strings.HasPrefix(up.CredentialBinding, FolderBindingPrefix) || strings.HasPrefix(up.RepositoryBinding, FolderBindingPrefix) {
		return Target{}, errFolderTarget
	}
	cbID, rbID := cur.CredentialBinding, cur.RepositoryBinding
	if up.CredentialBinding != "" {
		cbID = up.CredentialBinding
	}
	if up.RepositoryBinding != "" {
		rbID = up.RepositoryBinding
	}
	if _, _, e := m.bindings(actx, c.Tenant, cur.Workspace, cbID, rbID); e != nil {
		return Target{}, e
	}
	var out Target
	err := m.data.Mutate(actx, c.Tenant, func(sc store.Scope) error {
		now, err := txNow(actx, sc)
		if err != nil {
			return err
		}
		if err := adm.Lock(actx, sc, now); err != nil {
			return err
		}
		repo, err := sc.Ext(kindTarget)
		if err != nil {
			return err
		}
		rec, err := repo.Get(actx, id)
		if err != nil {
			return err
		}
		if rec.Int(model.ColVersion) != up.ExpectedVersion {
			return store.ErrConflict
		}
		rec["credential_binding"], rec["repository_binding"] = cbID, rbID
		rec["push_prefix"], rec["merge_bases"] = up.PushPrefix, strings.Join(up.MergeBases, ",")
		rec, err = repo.Update(actx, rec)
		if err != nil {
			return err
		}
		out = targetFrom(rec)
		return appendAudit(actx, sc, adm.Subject().Actor, adm.Subject().ActorKind, "gitpublish.target.updated", kindTarget, out.ID, targetMeta(out))
	})
	if err != nil {
		return Target{}, storeError(err)
	}
	return out, nil
}

// targetMeta is the bounded metadata of a target event: no binding secret,
// endpoint or path.
func targetMeta(t Target) map[string]any {
	return map[string]any{
		"workspace_id": t.Workspace.String(), "credential_binding": t.CredentialBinding, "repository_binding": t.RepositoryBinding,
		"push_prefix": t.PushPrefix, "merge_bases": strings.Join(t.MergeBases, ","), "version": strconv.FormatInt(t.Version, 10),
	}
}

// storeError maps a store failure onto the closed vocabulary.
func storeError(err error) error {
	if err == nil {
		return nil
	}
	var e *Error
	switch {
	case errors.As(err, &e):
		return e
	case errors.Is(err, store.ErrNotFound), errors.Is(err, store.ErrTenantViolation), errors.Is(err, store.ErrWorkspaceConfinement):
		return errNotFound
	case errors.Is(err, store.ErrConflict):
		return refuse("version_conflict", http.StatusConflict)
	case errors.Is(err, auth.ErrRouteUndecided), errors.Is(err, auth.ErrRouteDenied):
		return authError(err)
	}
	return errUnavailable
}

// ReviewRule is what the forge requires before a change merges into one merge
// base of a target, as the target's own forge identity reads it (see
// gp.ReviewRule for the counts).
type ReviewRule struct {
	Target     model.ID `json:"target"`
	Workspace  model.ID `json:"workspace"`
	Base       string   `json:"base"`
	Approvals  int      `json:"approvals"`
	Bypassable int      `json:"bypassable"`
	Bypassers  int      `json:"bypassers"`
	// Unread is why the rule could not be read (unsupported, host_unavailable or
	// a binding refusal); the counts are then zero and prove nothing.
	Unread string `json:"unread,omitempty"`
}

// ReviewRules reads the review rule on every merge base of the tenant's targets
// that publish as credentialBinding, each with one read-only token of that
// target. It changes nothing on the host. It reads the forge's rulesets only:
// classic branch protection is not read, so a base protected that way reads as
// no rule. No route serves it and it takes no caller or workspace: the
// composition root's caller authorizes the read, checking tenant-admin access
// or keeping only rows in the principal's workspaces (one credential binding
// can allow several workspaces).
func (m *Module) ReviewRules(ctx context.Context, tenant model.TenantID, credentialBinding string) ([]ReviewRule, error) {
	if !m.wired() {
		return nil, errUnavailable
	}
	var targets []Target
	err := m.data.View(ctx, tenant, func(sc store.Scope) error {
		recs, err := listAll(ctx, sc, kindTarget)
		for _, rec := range recs {
			if tg := targetFrom(rec); tg.CredentialBinding == credentialBinding {
				targets = append(targets, tg)
			}
		}
		return err
	})
	if err != nil {
		return nil, storeError(err)
	}
	out := []ReviewRule{}
	for _, tg := range targets {
		out = append(out, m.targetReviewRules(ctx, tenant, tg)...)
	}
	return out, nil
}

// WorkspaceTargets lists the tenant's targets in workspace. No route serves it
// and it takes no caller: the composition root uses it to grant a confined
// session of that workspace its approved push remotes.
func (m *Module) WorkspaceTargets(ctx context.Context, tenant model.TenantID, workspace model.ID) ([]Target, error) {
	if !m.wired() {
		return nil, errUnavailable
	}
	var targets []Target
	err := m.data.View(ctx, tenant, func(sc store.Scope) error {
		recs, err := listAll(ctx, sc, kindTarget, eq("workspace_id", workspace.String()))
		for _, rec := range recs {
			targets = append(targets, targetFrom(rec))
		}
		return err
	})
	if err != nil {
		return nil, storeError(err)
	}
	return targets, nil
}

func (m *Module) targetReviewRules(ctx context.Context, tenant model.TenantID, tg Target) []ReviewRule {
	rows := make([]ReviewRule, 0, len(tg.MergeBases))
	for _, base := range tg.MergeBases {
		rows = append(rows, ReviewRule{Target: tg.ID, Workspace: tg.Workspace, Base: base})
	}
	unread := func(code string) []ReviewRule {
		for i := range rows {
			rows[i].Unread = code
		}
		return rows
	}
	if len(rows) == 0 {
		return rows
	}
	rctx, cancel := context.WithTimeout(ctx, m.opts.AdmissionTimeout)
	defer cancel()
	cb, rb, e := m.bindings(rctx, tenant, tg.Workspace, tg.CredentialBinding, tg.RepositoryBinding)
	if e != nil {
		return unread(e.Code)
	}
	host, err := m.opts.Custody.OpenHost(rctx, tenant, cb, rb)
	if err != nil {
		return unread("host_unavailable")
	}
	tok, err := host.Mint(rctx, gp.EffectObserve)
	if err != nil {
		return unread("host_unavailable")
	}
	rel := &releaser{host: host, tok: tok}
	defer rel.release(ctx) // a panic still releases; release runs once
	for i := range rows {
		r, err := gp.ReadReviewRule(rctx, host, tok, rows[i].Base)
		switch {
		case errors.Is(err, gp.ErrNotSupported):
			rows[i].Unread = "unsupported"
		case err != nil:
			rows[i].Unread = "host_unavailable"
		default:
			rows[i].Approvals, rows[i].Bypassable, rows[i].Bypassers = r.Approvals, r.Bypassable, r.Bypassers
		}
	}
	if code := rel.release(ctx); code != "" && m.opts.OnReleaseFailure != nil {
		m.opts.OnReleaseFailure(tg.ID, code)
	}
	return rows
}
