// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// EngineApprovals is the one in-process approval service. Request, Wait,
// Decide and Cancel share the existing queue and audited transactions with REST. Decide
// reauthenticates the human and checks the same composed permission authority.
// Never expose this engine-authoritative port to an external caller.
type EngineApprovals struct{ module *Module }

func (m *Module) EngineApprovals() *EngineApprovals { return &EngineApprovals{module: m} }

type ApprovalRequest = createApprovalRequest
type Approval = approvalDTO
type ApprovalDecision = decisionDTO

type approvalData interface {
	View(context.Context, func(store.Scope) error) error
	Mutate(context.Context, func(store.Scope) error) error
}

type approvalTenantData struct {
	data   api.ModuleData
	tenant model.TenantID
}

func (d approvalTenantData) View(ctx context.Context, f func(store.Scope) error) error {
	return d.data.View(ctx, d.tenant, f)
}
func (d approvalTenantData) Mutate(ctx context.Context, f func(store.Scope) error) error {
	return d.data.Mutate(ctx, d.tenant, f)
}

func (a *EngineApprovals) scope(tenant model.TenantID) (approvalTenantData, api.ModuleContext, error) {
	if a == nil || a.module == nil || a.module.data == nil || tenant.IsZero() || tenant.IsSystem() {
		return approvalTenantData{}, api.ModuleContext{}, errors.New("approval service unavailable")
	}
	p, err := auth.NewSystemOperator("engine:approval-proposer", "governed engine approval service")
	return approvalTenantData{a.module.data, tenant}, api.ModuleContext{Tenant: tenant, Principal: p}, err
}

type requestPersonKey struct{}

// WithRequestPerson names the person behind a request that no session makes: whose credential
// a Claude Code hook sent, or whose account a gateway token is of. EngineApprovals.Request
// records them in launched_by, as it does a session's launcher, so their approval policies
// govern the request and a policy that wants another person refuses their approval. Pass only
// a person the engine verified, never a name that the request states.
func WithRequestPerson(ctx context.Context, person model.ID) context.Context {
	return context.WithValue(ctx, requestPersonKey{}, person)
}

// RequestPerson returns the audit actor of the person WithRequestPerson named, or "".
func RequestPerson(ctx context.Context) string {
	person, _ := ctx.Value(requestPersonKey{}).(model.ID)
	return sessionLauncher(auth.Principal{UserID: person})
}

func (a *EngineApprovals) Request(ctx context.Context, tenant model.TenantID, principal auth.Principal, in ApprovalRequest) (Approval, error) {
	requester, authenticated := api.RequestPrincipal(ctx)
	ctx = api.DetachRequestContext(ctx)
	d, mc, err := a.scope(tenant)
	if err != nil {
		return Approval{}, err
	}
	if principal.SessionIdentity != "" && in.LaunchedBy == "" {
		in.LaunchedBy = sessionLauncher(principal)
	}
	in.SessionAllowanceKey = boundSessionAllowanceKey(principal, in)
	if err := normalizeApprovalRequest(&in); err != nil {
		return Approval{}, err
	}
	if in.SessionRef != "" && principal.SessionIdentity == "" {
		return Approval{}, errors.New("approval session principal is required")
	}
	actor, actorKind := mc.Principal.Actor(), mc.Principal.ActorKind()
	requesterUser := ""
	if principal.SessionIdentity != "" {
		if principal.SessionIdentity != in.SessionRef || (!principal.SessionScope().IsZero() && principal.SessionScope() != tenant) {
			return Approval{}, errors.New("approval session scope mismatch")
		}
		// The launcher remains the authority ceiling, not the agent's person.
		// Separation of duty compares humans; the session proposes as itself.
		actor, actorKind = "session:"+principal.SessionIdentity, model.ActorAgent
	} else if !principal.UserID.IsZero() {
		return Approval{}, errors.New("an engine approval must be proposed by the session or automation")
	} else if authenticated && !requester.UserID.IsZero() {
		// Keep the initiating person for separation of duty. This is attribution,
		// not inherited authority: the transaction still uses the detached engine
		// context, and session proposals above remain attributed to the session.
		actor, actorKind, requesterUser = requester.Actor(), requester.ActorKind(), requester.UserID.String()
	}
	bound, err := a.module.approvalBound(ctx, tenant, in.Action, cmp.Or(in.RequestedByUser.String(), requesterUser), "")
	if err != nil {
		return Approval{}, err
	}
	if err := a.module.captureWorkspaceBaseline(ctx, d, mc, actor, actorKind, &in); err != nil {
		return Approval{}, err
	}
	var out Approval
	err = d.Mutate(ctx, func(sc store.Scope) error {
		var err error
		out, err = a.module.openApprovalRecord(ctx, sc, actor, actorKind, requesterUser, in, 0, a.module.clock.Now(), bound)
		return err
	})
	if err == nil {
		a.module.emitApprovalRequested(ctx, tenant, out)
	}
	return out, err
}

func (a *EngineApprovals) Read(ctx context.Context, tenant model.TenantID, ref string) (Approval, error) {
	ctx = api.DetachRequestContext(ctx)
	d, _, err := a.scope(tenant)
	if err != nil {
		return Approval{}, err
	}
	var out Approval
	err = d.View(ctx, func(sc store.Scope) error {
		repo, err := sc.Ext(approvalKind)
		if err != nil {
			return err
		}
		rec, err := repo.Get(ctx, model.ID(ref))
		if err != nil {
			return err
		}
		pols, err := a.module.approvalPolicies(ctx, sc, approvalPolicySubject(rec))
		if err != nil {
			return err
		}
		out = toApprovalDTO(rec, a.module.clock.Now(), liveRiskTier(pols, rec))
		return nil
	})
	return out, err
}

// ApprovedBySession counts, for each given session, the approvals of its actions that
// stand approved now (an approved request whose quorum no longer holds counts as
// expired, as every other read of it does). A session with none is absent. It is the
// read behind the session facts a console shows: one query for the whole page.
func (a *EngineApprovals) ApprovedBySession(ctx context.Context, tenant model.TenantID, sessionRefs []string) (map[string]int64, error) {
	out := map[string]int64{}
	if len(sessionRefs) == 0 {
		return out, nil
	}
	ctx = api.DetachRequestContext(ctx)
	d, _, err := a.scope(tenant)
	if err != nil {
		return nil, err
	}
	err = d.View(ctx, func(sc store.Scope) error {
		repo, err := sc.Ext(approvalKind)
		if err != nil {
			return err
		}
		pols, err := loadApprovalPolicies(ctx, sc)
		if err != nil {
			return err
		}
		now := a.module.clock.Now()
		q := model.Query{Limit: 1000, Filters: []model.Filter{
			{Column: colApprovalSessionRef, Op: model.OpIn, Value: sessionRefs},
			eq(colStatus, statusApproved),
		}}
		for {
			rows, page, err := repo.List(ctx, q)
			if err != nil {
				return err
			}
			for _, rec := range rows {
				pols, err := a.module.approvalPolicyLookup(ctx, sc, pols)(rec)
				if err != nil {
					return err
				}
				if approvalGrantStatus(rec, now, liveRiskTier(pols, rec)) == statusApproved {
					out[rec.String(colApprovalSessionRef)]++
				}
			}
			if !page.HasMore || page.Cursor == "" {
				return nil
			}
			q.Cursor = page.Cursor
		}
	})
	return out, err
}

// Decisions returns the immutable decision trail of one approval, the same rows
// GET /approvals/{id}/decisions answers, for a caller inside the engine that has
// no API credential (the local approval bridge's dual-control evidence read).
func (a *EngineApprovals) Decisions(ctx context.Context, tenant model.TenantID, ref string) ([]ApprovalDecision, error) {
	ctx = api.DetachRequestContext(ctx)
	d, _, err := a.scope(tenant)
	if err != nil {
		return nil, err
	}
	return listApprovalDecisions(ctx, d, model.ID(ref), nil)
}

func (a *EngineApprovals) List(ctx context.Context, tenant model.TenantID, action, status, cursor string) ([]Approval, model.Page, error) {
	ctx = api.DetachRequestContext(ctx)
	d, _, err := a.scope(tenant)
	if err != nil {
		return nil, model.Page{}, err
	}
	items := []Approval{}
	var page model.Page
	err = d.View(ctx, func(sc store.Scope) error {
		repo, err := sc.Ext(approvalKind)
		if err != nil {
			return err
		}
		q := model.Query{Limit: 200, Cursor: cursor, Filters: []model.Filter{eq(colAction, action)}}
		now := a.module.clock.Now()
		pols, err := loadApprovalPolicies(ctx, sc)
		if err != nil {
			return err
		}
		rows, p, err := listEffectiveApprovals(ctx, repo, q, status, now, a.module.approvalPolicyLookup(ctx, sc, pols), nil)
		if err != nil {
			return err
		}
		for _, r := range rows {
			pols, err := a.module.approvalPolicyLookup(ctx, sc, pols)(r)
			if err != nil {
				return err
			}
			items = append(items, toApprovalDTO(r, now, liveRiskTier(pols, r)))
		}
		page = p
		return nil
	})
	return items, page, err
}

type approvalWorkspaceDirContextKey struct{}

// WithApprovalWorkspaceDir attaches the caller's live workspace directory to ctx
// so EngineApprovals.Consume verifies the caller's workspace against the
// approval's bound baseline directory.
func WithApprovalWorkspaceDir(ctx context.Context, workspaceDir string) context.Context {
	workspaceDir = strings.TrimSpace(workspaceDir)
	if workspaceDir == "" {
		return ctx
	}
	return context.WithValue(ctx, approvalWorkspaceDirContextKey{}, workspaceDir)
}

func approvalWorkspaceDirFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	dir, _ := ctx.Value(approvalWorkspaceDirContextKey{}).(string)
	return strings.TrimSpace(dir)
}

func (a *EngineApprovals) Consume(ctx context.Context, tenant model.TenantID, ref, consumerID, policyVersion string) (ApprovalConsumption, error) {
	return a.ConsumeInWorkspace(ctx, tenant, ref, consumerID, policyVersion, approvalWorkspaceDirFromContext(ctx))
}

// ConsumeInWorkspace spends an approved grant while passing the caller's actual
// workspaceDir to VerifyBeforeConsume so directory binding is checked against
// the approval's baseline directory rather than only comparing baseline to itself.
func (a *EngineApprovals) ConsumeInWorkspace(ctx context.Context, tenant model.TenantID, ref, consumerID, policyVersion, workspaceDir string) (ApprovalConsumption, error) {
	if strings.TrimSpace(workspaceDir) == "" {
		workspaceDir = approvalWorkspaceDirFromContext(ctx)
	}
	ctx = api.DetachRequestContext(ctx)
	d, mc, err := a.scope(tenant)
	if err != nil {
		return ApprovalConsumption{}, err
	}
	consumerID = strings.TrimSpace(consumerID)
	if consumerID == "" || len(consumerID) > maxMatchLen || len(policyVersion) > maxMatchLen || containsInlineCredential(consumerID) || containsInlineCredential(policyVersion) {
		return ApprovalConsumption{}, errors.New("invalid approval consumer")
	}
	return a.module.consumeApproval(ctx, d, mc, model.ID(ref), consumeApprovalRequest{
		ConsumerID:    consumerID,
		PolicyVersion: policyVersion,
		WorkspaceDir:  strings.TrimSpace(workspaceDir),
	})
}

func (a *EngineApprovals) ConsumeEmergency(ctx context.Context, tenant model.TenantID, action, subjectKind, subjectRef string) (EmergencyConsumption, error) {
	ctx = api.DetachRequestContext(ctx)
	d, mc, err := a.scope(tenant)
	if err != nil {
		return EmergencyConsumption{}, err
	}
	guard := ApprovalRequest{Action: action, SubjectKind: subjectKind, SubjectRef: subjectRef}
	if err := normalizeApprovalRequest(&guard); err != nil {
		return EmergencyConsumption{}, err
	}
	return a.module.consumeEmergency(ctx, d, mc, consumeBreakGlassRequest{Action: guard.Action, SubjectKind: guard.SubjectKind, SubjectRef: guard.SubjectRef})
}

// Wait observes a queued request until a human decision, cancellation or expiry.
// The caller's deadline/cancellation always bounds the wait; no goroutine survives it.
func (a *EngineApprovals) Wait(ctx context.Context, tenant model.TenantID, ref string) (out Approval, err error) {
	ctx = api.DetachRequestContext(ctx)
	// Every return caused by expiry commits the terminal state before the caller
	// refuses its action. Live cancellation remains the exact-requester Cancel path.
	defer func() {
		deadline := errors.Is(ctx.Err(), context.DeadlineExceeded)
		if !deadline && (err != nil || out.Status != statusExpired) {
			return
		}
		if deadline {
			err = errors.Join(err, ctx.Err())
		}
		terminal, persistErr := a.persistWaitExpiry(ctx, tenant, ref, deadline)
		if persistErr != nil {
			err = errors.Join(err, persistErr)
			return
		}
		out = terminal
	}()
	timer := time.NewTicker(250 * time.Millisecond)
	defer timer.Stop()
	for {
		out, err := a.Read(ctx, tenant, ref)
		if err != nil {
			return Approval{}, err
		}
		if out.Status != statusPending {
			return out, nil
		}
		select {
		case <-ctx.Done():
			return Approval{}, ctx.Err()
		case <-timer.C:
		}
	}
}

// UseApprovalAuthority binds the existing authenticator/authorizer, never another
// identity service. An unwired in-process Decide refuses; REST retains its edge gate.
func (m *Module) UseApprovalAuthority(authenticator *auth.Authenticator, authorizer *auth.Authorizer) {
	m.approvalAuthenticator, m.approvalAuthorizer = authenticator, authorizer
}

// PermissionApprove is the right to decide an approval request.
const PermissionApprove = permApprovalAdmin

// approvers are the people who may decide an approval, over the bound authority.
func (m *Module) approvers() auth.Approvers {
	return auth.Approvers{Authenticator: m.approvalAuthenticator, Authorizer: m.approvalAuthorizer, Permission: PermissionApprove}
}

func (a *EngineApprovals) Decide(ctx context.Context, tenant model.TenantID, principal auth.Principal, ref string, in ApprovalDecisionRequest) (Approval, error) {
	ctx = api.DetachRequestContext(ctx)
	d, mc, err := a.scope(tenant)
	if err != nil {
		return Approval{}, err
	}
	if a.module.approvalAuthenticator == nil || a.module.approvalAuthorizer == nil {
		return Approval{}, errors.New("approval decision authority unavailable")
	}
	queued, ok := auth.QueuedCredentialFrom(principal)
	if !ok {
		return Approval{}, auth.ErrUnauthenticated
	}
	credential, err := a.module.approvalAuthenticator.BindQueuedCredential(ctx, queued)
	if err != nil {
		return Approval{}, err
	}
	current, err := a.module.approvalAuthenticator.RevalidateQueuedCredential(ctx, credential)
	if err != nil {
		return Approval{}, err
	}
	ctx = auth.WithStepUpSource(ctx, a.module.approvalAuthenticator.CurrentStepUp)
	_ = auth.StepUpPolicyFrom(ctx) // Resolve before SQLite opens the decision writer.
	decision := a.module.approvalAuthorizer.Authorize(ctx, auth.Request{Principal: current, Tenant: tenant, Permission: permApprovalAdmin, Resource: auth.ResourceFor(permApprovalAdmin)})
	if !decision.Allow {
		return Approval{}, approvalDecisionError{Status: http.StatusForbidden, Message: "approval decision is not authorized"}
	}
	mc.Principal = current
	return a.module.decideApproval(ctx, d, mc, model.ID(ref), in, true, false)
}

// ReviewPolicy answers whether an authored, enabled approval policy asks for
// human review. It uses the same ordered policy match as Request; unavailable
// or unreadable policy state is an error, never an implicit allow.
func (a *EngineApprovals) ReviewPolicy(ctx context.Context, tenant model.TenantID, action, subjectKind string) (policyRef string, err error) {
	requester, _ := api.RequestPrincipal(ctx)
	ctx = api.DetachRequestContext(ctx)
	d, _, err := a.scope(tenant)
	if err != nil {
		return "", err
	}
	err = d.View(ctx, func(sc store.Scope) error {
		policies, err := a.module.approvalPolicies(ctx, sc, requester.UserID.String())
		if err != nil {
			return err
		}
		for _, policy := range policies {
			if _, err := parseApprovalSpec(policy.Spec); err != nil {
				return errors.New("approval policy is unreadable")
			}
		}
		policyRef, _, _ = matchApprovalSpec(policies, action, subjectKind, "")
		return nil
	})
	return policyRef, err
}

// ApproversRequired is the number of distinct approvers the authored, enabled approval policy
// that governs action on subjectKind asks for, with that policy's reference: 0 and "" when none
// governs it. It is the same ordered match as Request and ReviewPolicy. Unavailable or
// unreadable policy state is an error, never zero.
func (a *EngineApprovals) ApproversRequired(ctx context.Context, tenant model.TenantID, action, subjectKind string) (policyRef string, required int, err error) {
	requester, _ := api.RequestPrincipal(ctx)
	ctx = api.DetachRequestContext(ctx)
	d, _, err := a.scope(tenant)
	if err != nil {
		return "", 0, err
	}
	err = d.View(ctx, func(sc store.Scope) error {
		policies, err := a.module.approvalPolicies(ctx, sc, requester.UserID.String())
		if err != nil {
			return err
		}
		for _, policy := range policies {
			if _, err := parseApprovalSpec(policy.Spec); err != nil {
				return errors.New("approval policy is unreadable")
			}
		}
		ref, spec, ok := matchApprovalSpec(policies, action, subjectKind, "")
		if ok {
			policyRef, required = ref, spec.RequiredApprovals
		}
		return nil
	})
	if err != nil {
		return "", 0, err
	}
	return policyRef, required, nil
}

// Cancel withdraws a pending request or revokes a session allowance through
// REST's audited transition. Other terminal decisions remain unchanged.
func (a *EngineApprovals) Cancel(ctx context.Context, tenant model.TenantID, principal auth.Principal, ref string) (Approval, error) {
	ctx = api.DetachRequestContext(ctx)
	d, mc, err := a.scope(tenant)
	if err != nil {
		return Approval{}, err
	}
	if principal.SessionIdentity == "" || principal.SessionScope() != tenant {
		return Approval{}, auth.ErrUnauthenticated
	}
	mc.Principal = principal
	return a.module.cancelApproval(ctx, d, mc, model.ID(ref))
}

// ReuseSessionAllowance spends a session decision for another identical effect.
// The engine supplies a digest of the effective input and process fence, never a
// caller-selected rule. The original decision and every use remain in the ledger.
func (a *EngineApprovals) ReuseSessionAllowance(ctx context.Context, tenant model.TenantID, principal auth.Principal, in ApprovalRequest, consumer string) (string, error) {
	if !in.SessionScopeAllowed || in.SessionAllowanceKey == "" || in.Review == nil {
		return "", nil
	}
	if principal.SessionIdentity == "" || principal.SessionIdentity != in.SessionRef || principal.SessionScope() != tenant {
		return "", auth.ErrUnauthenticated
	}
	in.SessionAllowanceKey = boundSessionAllowanceKey(principal, in)
	in.LaunchedBy = sessionLauncher(principal)
	ctx = api.DetachRequestContext(ctx)
	data, _, err := a.scope(tenant)
	if err != nil {
		return "", err
	}
	// The folder of a decision is read between two transactions, never inside one: checked holds
	// what each stored state came to, and a state not in it yet ends the transaction to be read.
	checked := map[string]error{}
	for {
		ref, err := a.reuseSessionAllowance(ctx, data, in, consumer, checked)
		var unread unreadFolderState
		if !errors.As(err, &unread) {
			return ref, err
		}
		state := string(unread)
		checked[state] = a.module.workspaceDrift.VerifyBeforeReuse(ctx, tenant, in.WorkspaceDir, []byte(state))
	}
}

// unreadFolderState is a recorded folder state that has to be compared before its decision is used.
type unreadFolderState string

func (unreadFolderState) Error() string { return "the session's folder has to be compared first" }

// reuseSessionAllowance is one attempt of ReuseSessionAllowance. It fails with unreadFolderState,
// nothing written, for a state that is not in checked.
func (a *EngineApprovals) reuseSessionAllowance(ctx context.Context, data approvalData, in ApprovalRequest, consumer string, checked map[string]error) (ref string, err error) {
	err = data.Mutate(ctx, func(sc store.Scope) error {
		policies, err := a.module.approvalPolicies(ctx, sc, auth.PersonRefFromActor(in.LaunchedBy).User)
		if err != nil {
			return err
		}
		for _, policy := range policies {
			if _, err := parseApprovalSpec(policy.Spec); err != nil {
				return errors.New("approval policy is unreadable")
			}
		}
		if policy, _, _ := matchApprovalSpec(policies, in.Action, in.SubjectKind, ""); policy != "" {
			return nil
		}
		repo, err := sc.Ext(approvalKind)
		if err != nil {
			return err
		}
		rows, err := listAll(ctx, repo, eq(colApprovalSessionRef, in.SessionRef), eq(colAction, in.Action), eq(colStatus, statusApproved))
		if err != nil {
			return err
		}
		var declined model.ID
		for _, row := range rows {
			if !row.Bool(colSessionScopeAllowed) || row.String(colSubjectKind) != in.SubjectKind {
				continue
			}
			var review approvalReviewRecord
			if err := json.Unmarshal([]byte(row.String(colApprovalReview)), &review); err != nil {
				return err
			}
			if review.SessionAllowanceKey != in.SessionAllowanceKey {
				continue
			}
			allowed, err := sessionDecisionsAllow(ctx, sc, model.ID(row.String(model.ColID)))
			if err != nil {
				return err
			}
			if !allowed {
				continue
			}
			if approvalGrantStatus(row, a.module.clock.Now(), liveRiskTier(policies, row)) != statusApproved {
				continue
			}
			meta := map[string]any{"scope": "session", "consumer_id": consumer, "subject_ref": in.SubjectRef}
			if state := row.String(colWorkspaceSnapshot); state != "" {
				if in.WorkspaceDir == "" || a.module.workspaceDrift == nil {
					continue // the folder cannot be compared: a person is asked
				}
				verr, ok := checked[state]
				if !ok {
					return unreadFolderState(state)
				}
				if verr != nil {
					declined = model.ID(row.String(model.ColID))
					continue
				}
				meta["workspace_git"] = workspaceDriftOutcomeVerified
			}
			// Serialize this use with revocation under the repository's existing
			// version check. A concurrent cancellation refuses this use.
			if _, err := repo.Update(ctx, row); err != nil {
				return err
			}
			ev, err := sc.Audit().Append(ctx, model.AuditDraft{Actor: "session:" + in.SessionRef, ActorKind: model.ActorAgent, Action: "governance.approval.session.use", TargetKind: approvalKind, TargetID: model.ID(row.String(model.ColID)), Meta: meta})
			if err != nil {
				return err
			}
			if ev.Seq == 0 {
				return errors.New("session allowance audit unavailable")
			}
			ref = row.String(model.ColID)
			return nil
		}
		if !declined.IsZero() { // what Git runs in the folder changed since: a person is asked again
			_, err := sc.Audit().Append(ctx, model.AuditDraft{Actor: "session:" + in.SessionRef, ActorKind: model.ActorAgent, Action: "governance.approval.session.reuse_declined", TargetKind: approvalKind, TargetID: declined, Meta: map[string]any{"scope": "session", "consumer_id": consumer, "subject_ref": in.SubjectRef, "reason": "workspace_git_changed"}})
			return err
		}
		return nil
	})
	return ref, err
}

func sessionDecisionsAllow(ctx context.Context, sc store.Scope, id model.ID) (bool, error) {
	repo, err := sc.Ext(decisionKind)
	if err != nil {
		return false, err
	}
	rows, err := listAll(ctx, repo, eq(colApprovalID, id.String()))
	if err != nil || len(rows) == 0 {
		return false, err
	}
	for _, row := range rows {
		if row.String(colDecision) != decisionApprove || row.String(colDecisionScope) != "session" {
			return false, nil
		}
	}
	return true, nil
}

func boundSessionAllowanceKey(principal auth.Principal, in ApprovalRequest) string {
	if in.SessionAllowanceKey == "" {
		return ""
	}
	digest := sha256.Sum256([]byte(fmt.Sprintf("%s:%v:%s", in.SessionRef, principal.SessionFence, in.SessionAllowanceKey)))
	return hex.EncodeToString(digest[:])
}
