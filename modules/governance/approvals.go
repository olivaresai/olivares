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
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/connectors/redact"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/sdk/event"
	sdkmodel "github.com/olivaresai/olivares/sdk/model"
)

// Approval lifecycle states. Only a session allowance can move from approved
// to canceled, when its requester or an administrator revokes it.
const (
	statusPending  = "pending"
	statusApproved = "approved"
	statusRejected = "rejected"
	statusCanceled = "canceled"
	statusExpired  = "expired"
)

// Decision values recorded in the immutable trail.
const (
	decisionApprove = "approve"
	decisionReject  = "reject"
)

// Approval prose is bounded before storage and kept out of audit Meta.
const maxApprovalReasonLen = 64 << 10
const maxNoteLen = 4096

// maxDecisionRetries bounds the optimistic-concurrency retry of a decision: a
// concurrent threshold crossing makes the loser's version-checked update conflict;
// it reloads and re-evaluates. A handful of approvers never needs more than this.
const maxDecisionRetries = 6

// createApprovalRequest opens a human-in-the-loop request. A matching approval
// POLICY (if any) is authoritative for the threshold/timeouts — a requester cannot
// lower their own approval bar; only when no policy matches do the request's own
// values (or the default of one approval) apply.
type createApprovalRequest struct {
	// Set only by the engine for a reviewable session tool request.
	SessionScopeAllowed bool            `json:"-"`
	SessionAllowanceKey string          `json:"-"`
	SessionRef          string          `json:"session_ref,omitempty"`
	SubjectKind         string          `json:"subject_kind"`
	SubjectRef          string          `json:"subject_ref"`
	Action              string          `json:"action"`
	Reason              string          `json:"reason,omitempty"`
	Review              *ApprovalReview `json:"review,omitempty"`
	// ReasonMasks is internal masker provenance over the pre-pattern-clean
	// reason. Wire input never supplies exemptions for marker-looking text.
	ReasonMasks []redact.GeneratedMaskSpan `json:"-"`
	// RequestedBy is the person accountable for the approval, distinct from the
	// system actor when an engine proposes a scheduled fire.
	RequestedBy     string   `json:"-"`
	RequestedByUser model.ID `json:"-"`
	// ReviewMasks is generated provenance relative to the pre-clean Review.Text.
	// Like ReasonMasks, it is internal only and is never stored or emitted.
	ReviewMasks       []redact.GeneratedMaskSpan `json:"-"`
	RequiredApprovals int                        `json:"required_approvals,omitempty"`
	ExpiresInSeconds  int64                      `json:"expires_in_seconds,omitempty"`
	EscalateInSeconds int64                      `json:"escalate_in_seconds,omitempty"`
	// LaunchedBy is the audit actor of the person who launched the session that asks, of
	// the person behind a request that no session makes (WithRequestPerson), or of whose
	// change a classified publication carries. Internal only, never wire input. Display,
	// the person whose approval policies govern the request (policyPerson), and the
	// person a policy that requires someone other than the launcher excludes.
	LaunchedBy string `json:"-"`
	// Origin is "ask" when Ask Olivares opens the request for the person. It is
	// set from the requesting principal, never decoded from a body.
	Origin string `json:"-"`
	// ChangeClass and ChangePaths are the class of the change a publication
	// proposes and the paths that decided it, set by the engine from the
	// proposal's own commit. Internal only: a requester never picks its class.
	ChangeClass string   `json:"-"`
	ChangePaths []string `json:"-"`
	// WorkspaceDir, WorkspaceSnapshot, and WorkspaceBaselineMeta are internal-only
	// workspace tree-drift bindings captured when the approval opens and verified
	// fail-closed before consume. Never decoded from wire input or exposed in DTOs.
	WorkspaceDir          string         `json:"-"`
	WorkspaceSnapshot     string         `json:"-"`
	WorkspaceBaselineMeta map[string]any `json:"-"`
}

// approvalDTO is the request view. Status is the EFFECTIVE status (expiry derived
// at read), so every read surface agrees regardless of whether a sweep has yet
// materialized the expiry into storage. RiskTier is likewise DERIVED at read from
// the live classification (policy ∨ built-in default, risktier.go) — never a
// stored snapshot a later policy change could invalidate.
type approvalDTO struct {
	SessionScopeAllowed bool            `json:"session_scope_allowed,omitempty"`
	SessionRef          string          `json:"session_ref,omitempty"`
	ID                  string          `json:"id"`
	SubjectKind         string          `json:"subject_kind,omitempty"`
	SubjectRef          string          `json:"subject_ref,omitempty"`
	Action              string          `json:"action,omitempty"`
	RequestedBy         string          `json:"requested_by,omitempty"`
	LaunchedBy          string          `json:"launched_by,omitempty"`
	Origin              string          `json:"origin,omitempty"`
	Status              string          `json:"status"`
	RiskTier            string          `json:"risk_tier"`
	RequiredApprovals   int64           `json:"required_approvals"`
	ApproveCount        int64           `json:"approve_count"`
	RejectCount         int64           `json:"reject_count"`
	Reason              string          `json:"reason,omitempty"`
	Review              *ApprovalReview `json:"review,omitempty"`
	PolicyRef           string          `json:"policy_ref,omitempty"`
	ExpiresAt           string          `json:"expires_at,omitempty"`
	EscalateAt          string          `json:"escalate_at,omitempty"`
	Escalated           bool            `json:"escalated"`
	// EscalatedTo is the name of the group whose people were asked to decide, because
	// nobody had in time. Absent when no group was asked.
	EscalatedTo string `json:"escalated_to,omitempty"`
	DecidedAt   string `json:"decided_at,omitempty"`
	// GrantExpiresAt is when an approved grant ends, as its approvers chose: from then
	// the request reads expired and cannot be spent. Absent when no approver chose one.
	GrantExpiresAt string `json:"grant_expires_at,omitempty"`
	// ClosedByRestart: the server restarted while the request waited and closed it, so the
	// call did not run. Its status is canceled.
	ClosedByRestart bool `json:"closed_by_restart,omitempty"`
	// CreatedAt is when the request was made: a console draws its wait from then.
	CreatedAt string `json:"created_at,omitempty"`
	// Consumed is set once a caller has spent this approval's single use. A caller
	// that must not reuse a spent grant (a privileged launch) reads it, never who
	// spent it.
	Consumed bool `json:"consumed,omitempty"`
	// ChangeClass and ChangePaths: what the publication this request is for
	// touches, when an approval policy asked for it.
	ChangeClass string   `json:"change_class,omitempty"`
	ChangePaths []string `json:"change_paths,omitempty"`
	// SpendableUntil is when the ship gate stops reusing an approved, unspent grant:
	// decided_at plus the gate's reuse window. Absent on any other request and when
	// no gate window is wired.
	SpendableUntil string `json:"spendable_until,omitempty"`
}

// withSpendableUntil sets SpendableUntil on an approved, unspent grant of tenant.
func (m *Module) withSpendableUntil(dto approvalDTO, tenant model.TenantID) approvalDTO {
	if m.grantReuseWindow == nil || dto.Status != statusApproved || dto.Consumed {
		return dto
	}
	window := m.grantReuseWindow(tenant)
	decided, err := model.ParseTimestamp(dto.DecidedAt)
	if window <= 0 || err != nil {
		return dto
	}
	dto.SpendableUntil = model.NewTimestamp(decided.Time().Add(window)).String()
	return dto
}

// askedGroupName is the name of the group rec was escalated to, or "" when none was asked.
func askedGroupName(rec model.Record) string {
	if rec.String(colEscalatedGroup) == "" {
		return ""
	}
	return rec.String(colEscalatedGroupName)
}

func toApprovalDTO(rec model.Record, now model.Timestamp, tier ActionRiskTier) approvalDTO {
	required := recordApprovalFloor(rec, tier)
	status := approvalGrantStatus(rec, now, tier)
	return approvalDTO{
		SessionScopeAllowed: rec.Bool(colSessionScopeAllowed),
		ID:                  rec.String(model.ColID), SessionRef: rec.String(colApprovalSessionRef), SubjectKind: rec.String(colSubjectKind), SubjectRef: rec.String(colSubjectRef),
		Action: rec.String(colAction), RequestedBy: rec.String(colRequestedBy), LaunchedBy: rec.String(colLaunchedBy), Status: status,
		Origin:            rec.String(colApprovalOrigin),
		RiskTier:          string(tier),
		RequiredApprovals: required, ApproveCount: rec.Int(colApproveCount), RejectCount: rec.Int(colRejectCount),
		Reason: rec.String(colReason), PolicyRef: rec.String(colPolicyRef),
		Review:    storedApprovalReview(rec),
		ExpiresAt: rec.String(colExpiresAt), EscalateAt: rec.String(colEscalateAt),
		Escalated: rec.String(colEscalatedAt) != "", DecidedAt: rec.String(colDecidedAt),
		GrantExpiresAt:  rec.String(colGrantExpiresAt),
		ClosedByRestart: rec.Bool(colClosedByRestart),
		CreatedAt:       rec.String(model.ColCreatedAt),
		Consumed:        rec.String(colConsumedBy) != "",
		EscalatedTo:     askedGroupName(rec),
		ChangeClass:     rec.String(colChangeClass), ChangePaths: storedChangePaths(rec),
	}
}

// storedChangePaths decodes the paths a request recorded; a row without any
// (every request before this column, or one no policy classified) has none.
func storedChangePaths(rec model.Record) []string {
	text := rec.String(colChangePaths)
	if text == "" {
		return nil
	}
	var paths []string
	if json.Unmarshal([]byte(text), &paths) != nil {
		return nil
	}
	return paths
}

// approvalGrantStatus leaves terminal decision history untouched while exposing
// an under-floor approved grant as unavailable to all read and consume callers.
func approvalGrantStatus(rec model.Record, now model.Timestamp, tier ActionRiskTier) string {
	status := effectiveStatus(rec, now)
	if status == statusApproved && rec.Int(colApproveCount) < recordApprovalFloor(rec, tier) {
		return statusExpired
	}
	return status
}

// effectiveStatus is the authoritative status: the stored status unless the
// request is still pending past its expiry, or approved past the end its approvers
// chose, in which case it is "expired". Every security decision (decide/cancel/consume)
// re-derives this, so a request shown expired at read can never receive a binding
// decision or be spent even before a sweep persists it.
func effectiveStatus(rec model.Record, now model.Timestamp) string {
	stored := rec.String(colStatus)
	if stored == statusApproved {
		if end, ok := tsValue(rec, colGrantExpiresAt); ok && !now.Before(end) {
			return statusExpired
		}
	}
	if stored != statusPending {
		return stored
	}
	if exp, ok := tsValue(rec, colExpiresAt); ok && !now.Before(exp) {
		return statusExpired
	}
	return statusPending
}

// tsValue parses a stored timestamp column, returning ok=false when null/empty/malformed.
func tsValue(rec model.Record, col string) (model.Timestamp, bool) {
	s := rec.String(col)
	if s == "" {
		return model.Timestamp{}, false
	}
	ts, err := model.ParseTimestamp(s)
	if err != nil {
		return model.Timestamp{}, false
	}
	return ts, true
}

// consumedFresh reports whether an approval's single-use consume is still inside the short
// transport-retry idempotency window (F-02). A missing/unparseable consumed_at is NOT
// fresh (fail-closed: no evidence of a recent consume ⇒ the grant is spent, deny-closed).
func consumedFresh(rec model.Record, now model.Timestamp) bool {
	consumedAt, ok := tsValue(rec, colConsumedAt)
	if !ok {
		return false
	}
	return now.Before(model.NewTimestamp(consumedAt.Time().Add(consumeIdempotencyWindow)))
}

// handleCreateApproval opens an approval request. Write-tier (any editor may
// request); self-audited.
func (m *Module) handleCreateApproval(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	var in createApprovalRequest
	if !decodeJSON(w, r, &in) {
		return
	}
	if err := normalizeApprovalRequest(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody(err.Error()))
		return
	}
	if mc.Principal.IsAskOrigin() {
		in.Origin = approvalOriginAsk
	}
	// A session reference is authority-bearing: stop and cancellation use it.
	// Only the authenticated session can name it; people file outside a session.
	sid := mc.Principal.SessionIdentity
	if (in.SessionRef != "" && in.SessionRef != sid) || (sid != "" && mc.Principal.SessionScope() != mc.Tenant) {
		writeJSON(w, http.StatusForbidden, errorBody("session_ref must belong to the caller's session"))
		return
	}
	in.SessionRef = sid
	actor, actorKind, userID := mc.Principal.Actor(), mc.Principal.ActorKind(), mc.Principal.UserID.String()
	if sid != "" {
		actor, actorKind, userID = "session:"+sid, model.ActorAgent, ""
		in.LaunchedBy = sessionLauncher(mc.Principal)
	}
	bound, err := m.approvalBound(r.Context(), mc.Tenant, in.Action, cmp.Or(in.RequestedByUser.String(), userID), "")
	if err != nil {
		writeStoreError(w, err)
		return
	}
	if err := m.captureWorkspaceBaseline(r.Context(), mc.Data, mc, actor, actorKind, &in); err != nil {
		var refusal approvalDecisionError
		if errors.As(err, &refusal) {
			writeJSON(w, refusal.Status, errorBodyCode(refusal.Code, refusal.Message))
			return
		}
		writeStoreError(w, err)
		return
	}
	now := m.clock.Now()
	var out approvalDTO
	err = mc.Data.Mutate(r.Context(), func(sc store.Scope) error {
		var ierr error
		out, ierr = m.openApprovalRecord(r.Context(), sc, actor, actorKind, userID, in, 0, now, bound)
		return ierr
	})
	if err != nil {
		writeStoreError(w, err)
		return
	}
	// Post-commit: announce the pending request on the bus so eventing
	// subscribers authorized for governance:approval:read can react.
	m.emitApprovalRequested(r.Context(), mc.Tenant, out)
	writeJSON(w, http.StatusCreated, out)
}

// openApprovalRecord opens a pending approval row plus its create self-audit
// inside the caller's transaction, applying the same policy match +
// CRITICAL floor as the HTTP create. It is the in-module entry the kill-switch
// re-enable and the guardian HITL loop use — the engine derives the
// threshold; a caller can never lower its own bar. minRequired is the CALLER'S
// own non-negotiable floor on top (0 = none): the kill-switch re-enable opens
// at two distinct humans even when an operator approval policy downgrades the
// security.killswitch.* tier (the tier — and with it the AAL3 decision bar —
// IS operator-tunable per the two-human quorum of a re-enable is not).
// The caller emits approval.requested AFTER its transaction commits.
func (m *Module) openApprovalRecord(ctx context.Context, sc store.Scope, actor, actorKind, userID string, in createApprovalRequest, minRequired int64, now model.Timestamp, bound ...int64) (approvalDTO, error) {
	if in.SessionScopeAllowed && (in.SessionRef == "" || !sessionToolRequest(in.Action, in.SubjectKind)) {
		return approvalDTO{}, errors.New("session scope requires a provider permission request bound to a session")
	}
	in.LaunchedBy = RecordedLauncher(in.SessionRef, in.ChangeClass, in.LaunchedBy, RequestPerson(ctx))
	// A matching approval policy selects threshold + windows; bound caps that threshold at
	// the people there are (boundedByPeople). It also selects
	// for the action's explicit risk tier.
	required := int64(in.RequiredApprovals)
	expiresIn, escalateIn := in.ExpiresInSeconds, in.EscalateInSeconds
	policyRef := ""
	spec, matched := approvalSpec{}, false
	subject := policyPerson(cmp.Or(in.RequestedByUser.String(), userID), in.SessionRef, in.ChangeClass, in.LaunchedBy)
	if pid, s, ok, err := m.matchApprovalPolicy(ctx, sc, subject, in.Action, in.SubjectKind, in.ChangeClass); err != nil {
		return approvalDTO{}, err
	} else if ok {
		policyRef, spec, matched = pid, s, true
		required = int64(spec.RequiredApprovals)
		expiresIn, escalateIn = spec.ExpiresInSeconds, spec.EscalateInSeconds
	}
	if required < 1 {
		required = 1
	}
	// Dual-authorization floor (NIST AC-3(2)): a CRITICAL action starts at
	// two distinct human approvers, except session launches which use the configured
	// quorum (one by default). Neither the requester nor a matching policy
	// can open it lower (deny-closed; handleDecide re-derives the same floor).
	tier := resolveRiskTier(spec, matched, in.Action)
	required = actionApprovalFloor(in.Action, required, tier)
	if len(bound) > 0 && required > bound[0] && boundedByPeople(in.Action, cmp.Or(in.RequestedByUser.String(), userID), in.Origin, policyRef) {
		required = bound[0]
	}
	if required < minRequired {
		required = minRequired
	}
	rec := model.Record{
		colApprovalSessionRef: in.SessionRef, colSubjectKind: in.SubjectKind, colSubjectRef: in.SubjectRef, colAction: in.Action,
		colRequestedBy: cmp.Or(in.RequestedBy, actor), colRequestedByUser: userID,
		colStatus: statusPending, colRequiredApproval: required, colApproveCount: int64(0), colRejectCount: int64(0),
		colReason: in.Reason, colPolicyRef: policyRef,
	}
	if !in.RequestedByUser.IsZero() {
		rec[colRequestedByUser] = in.RequestedByUser.String()
	}
	if in.LaunchedBy != "" {
		rec[colLaunchedBy] = in.LaunchedBy
	}
	if in.Origin != "" {
		rec[colApprovalOrigin] = in.Origin
	}
	if in.ChangeClass != "" {
		encoded, err := json.Marshal(in.ChangePaths)
		if err != nil {
			return approvalDTO{}, err
		}
		rec[colChangeClass], rec[colChangePaths] = in.ChangeClass, string(encoded)
	}
	if in.Review != nil {
		encoded, err := json.Marshal(approvalReviewRecord{ApprovalReview: *in.Review, SessionAllowanceKey: in.SessionAllowanceKey})
		if err != nil {
			return approvalDTO{}, err
		}
		rec[colApprovalReview] = string(encoded)
	}
	if in.WorkspaceSnapshot != "" {
		rec[colWorkspaceSnapshot] = in.WorkspaceSnapshot
	}
	if in.SessionScopeAllowed && !matched {
		rec[colSessionScopeAllowed] = true
	}
	if expiresIn > 0 {
		rec[colExpiresAt] = model.NewTimestamp(now.Time().Add(time.Duration(expiresIn) * time.Second)).String()
	}
	if escalateIn > 0 {
		rec[colEscalateAt] = model.NewTimestamp(now.Time().Add(time.Duration(escalateIn) * time.Second)).String()
	}
	repo, err := sc.Ext(approvalKind)
	if err != nil {
		return approvalDTO{}, err
	}
	created, err := repo.Create(ctx, rec)
	if err != nil {
		return approvalDTO{}, err
	}
	out := toApprovalDTO(created, now, tier)
	// risk_tier rides the immutable audit Meta: the ledger snapshots the
	// classification under which this request was opened.
	_, err = sc.Audit().Append(ctx, model.AuditDraft{
		Actor: actor, ActorKind: actorKind,
		Action: "governance.approval.create", TargetKind: approvalKind, TargetID: model.ID(created.String(model.ColID)),
		Meta: approvalCreateMeta(in, required, tier),
	})
	return out, err
}

// approvalCreateMeta is the immutable audit Meta of a new request. A
// classified publication also carries its class and the paths that decided it,
// never diff content.
func approvalCreateMeta(in createApprovalRequest, required int64, tier ActionRiskTier) map[string]any {
	meta := map[string]any{
		"action": in.Action, "subject_kind": in.SubjectKind, "required_approvals": required, "risk_tier": string(tier),
	}
	if in.ChangeClass != "" {
		meta["change_class"], meta["change_paths"] = in.ChangeClass, in.ChangePaths
	}
	if len(in.WorkspaceBaselineMeta) > 0 {
		meta["workspace_drift_baseline"] = in.WorkspaceBaselineMeta
	}
	return meta
}

// loadApprovalPolicies returns every enabled approval policy in store order
// (id), the deterministic match order matchApprovalSpec applies.
func loadApprovalPolicies(ctx context.Context, sc store.Scope) ([]model.Policy, error) {
	var out []model.Policy
	q := model.Query{Filters: []model.Filter{eq("kind", policyKindApproval), eq("enabled", true)}, Limit: listCap}
	for {
		pols, page, err := sc.Policies().List(ctx, q)
		if err != nil {
			return nil, err
		}
		out = append(out, pols...)
		if !page.HasMore || page.Cursor == "" {
			return out, nil
		}
		q.Cursor = page.Cursor
	}
}

// matchApprovalSpec returns the first policy of pols that governs the
// (action, subjectKind): an empty match field is a wildcard, a set field must
// equal. pols must be in store order (id) for determinism.
//
// changeClass is the class of the change a publication proposes, or "" for a
// request no policy classified. A policy that names a class governs only a
// request of that class and is preferred over one that names none; a request
// without a class is governed by the policies that name none, as before.
func matchApprovalSpec(pols []model.Policy, action, subjectKind, changeClass string) (string, approvalSpec, bool) {
	fallbackID, fallback, found := "", approvalSpec{}, false
	for _, p := range pols {
		spec, perr := parseApprovalSpec(p.Spec)
		if perr != nil {
			continue // a corrupt approval policy is skipped here (it cannot grant); abac corruption is the fail-closed path
		}
		if !spec.appliesToAction(action) || (spec.Match.SubjectKind != "" && spec.Match.SubjectKind != subjectKind) {
			continue
		}
		switch {
		case spec.Match.ChangeClass != "" && spec.Match.ChangeClass == changeClass:
			return p.ID.String(), spec, true
		case spec.Match.ChangeClass == "" && !found:
			fallbackID, fallback, found = p.ID.String(), spec, true
		}
	}
	return fallbackID, fallback, found
}

// requiresOtherThanLauncher reports whether any enabled approval policy that
// governs the request asks for someone other than the launcher. Unlike the
// threshold, which one policy sets, this restriction is the sum of the policies
// that apply: a policy that names a class never lifts it from one that names
// none.
func requiresOtherThanLauncher(pols []model.Policy, action, subjectKind, changeClass string) bool {
	for _, p := range pols {
		spec, err := parseApprovalSpec(p.Spec)
		if err != nil || !spec.RequireOtherThanLauncher || !spec.appliesToAction(action) ||
			(spec.Match.SubjectKind != "" && spec.Match.SubjectKind != subjectKind) {
			continue
		}
		if spec.Match.ChangeClass == "" || spec.Match.ChangeClass == changeClass {
			return true
		}
	}
	return false
}

// matchApprovalPolicy returns the first enabled approval policy that governs the
// (action, subjectKind, changeClass) — loadApprovalPolicies + matchApprovalSpec in one call.
func (m *Module) matchApprovalPolicy(ctx context.Context, sc store.Scope, userID, action, subjectKind, changeClass string) (string, approvalSpec, bool, error) {
	pols, err := m.approvalPolicies(ctx, sc, userID)
	if err != nil {
		return "", approvalSpec{}, false, err
	}
	id, spec, ok := matchApprovalSpec(pols, action, subjectKind, changeClass)
	return id, spec, ok, nil
}

// liveRiskTier re-derives an approval's CURRENT risk tier from the live policy
// set + the built-in default. Every security decision and every read derives the
// tier this way — a stored snapshot could be invalidated by a later policy
// change, and the live derivation is the deny-closed one.
func liveRiskTier(pols []model.Policy, rec model.Record) ActionRiskTier {
	_, spec, matched := matchApprovalSpec(pols, rec.String(colAction), rec.String(colSubjectKind), rec.String(colChangeClass))
	return resolveRiskTier(spec, matched, rec.String(colAction))
}

// handleListApprovals filters by the same effective status used by every decision, and by whether a grant was spent (consumed=true or false); decided_since lists the requests decided at or after an RFC 3339 time, newest first, each with who decided it.
// Lazy expiry is skipped before the matching page and its continuation are formed.
func (m *Module) handleListApprovals(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	q := listQuery(w, r)
	status := r.URL.Query().Get("status")
	if v := r.URL.Query().Get("action"); v != "" {
		q.Filters = append(q.Filters, eq(colAction, v))
	}
	if values, ok := r.URL.Query()["consumed"]; ok {
		switch {
		case len(values) == 1 && values[0] == "false":
			q.Filters = append(q.Filters, model.Filter{Column: colConsumedBy, Op: model.OpIsNull})
		case len(values) == 1 && values[0] == "true":
			q.Filters = append(q.Filters, model.Filter{Column: colConsumedBy, Op: model.OpNotNull})
		default:
			writeJSON(w, http.StatusBadRequest, errorBody("consumed must be true or false"))
			return
		}
	}
	decidedSince := false
	if raw := r.URL.Query().Get("decided_since"); raw != "" {
		at, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, errorBody("decided_since must be an RFC 3339 time"))
			return
		}
		if status != "" || q.Cursor != "" {
			writeJSON(w, http.StatusBadRequest, errorBody("decided_since lists decided requests newest first; it takes no status or cursor"))
			return
		}
		decidedSince = true
		q.Filters = append(q.Filters, model.Filter{Column: colDecidedAt, Op: model.OpGte, Value: model.NewTimestamp(at).String()})
		q.Sort = []model.Sort{{Column: colDecidedAt, Desc: true}}
	}
	now := m.clock.Now()
	reader := m.newApprovalReader(r.Context(), mc)
	// A caller without governance:approval:read lists only its own sessions' tool requests, and
	// among the pending ones those its group was asked to decide: no filter of the store holds
	// both, so there every pending request is read and reads alone keeps the caller's.
	if reader.ownOnly && (status != statusPending || !reader.asked.any()) {
		q.Filters = append(q.Filters, eq(colLaunchedBy, "user:"+reader.caller.User),
			model.Filter{Column: colAction, Op: model.OpIn, Value: launcherActions})
	}
	out := listResponse[approvalReadDTO]{Items: []approvalReadDTO{}}
	err := mc.Data.View(reader.readContext(r.Context()), func(sc store.Scope) error {
		repo, err := sc.Ext(approvalKind)
		if err != nil {
			return err
		}
		// One tenant snapshot for Community; a configured resolver selects per requester.
		pols, err := loadApprovalPolicies(r.Context(), sc)
		if err != nil {
			return err
		}
		lookup := m.approvalPolicyLookup(r.Context(), sc, pols)
		recs, page, err := listEffectiveApprovals(r.Context(), repo, q, status, now, lookup, func(rec model.Record, pols []model.Policy) (bool, error) {
			return reader.reads(r.Context(), sc, rec, pols)
		})
		if err != nil {
			return err
		}
		for _, rec := range recs {
			pols, err := lookup(rec)
			if err != nil {
				return err
			}
			item, err := reader.view(r.Context(), sc, rec, now, pols, m.withSpendableUntil(toApprovalDTO(rec, now, liveRiskTier(pols, rec)), mc.Tenant))
			if err != nil {
				return err
			}
			if decidedSince {
				if item.DecidedBy, err = reader.decidedBy(r.Context(), sc, rec); err != nil {
					return err
				}
			}
			out.Items = append(out.Items, item)
		}
		out.Cursor, out.HasMore = page.Cursor, page.HasMore
		return nil
	})
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// handleGetApproval returns one request with its effective status.
func (m *Module) handleGetApproval(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	id := model.ID(chi.URLParam(r, "id"))
	if id.IsZero() {
		writeJSON(w, http.StatusBadRequest, errorBody("invalid id"))
		return
	}
	now := m.clock.Now()
	reader := m.newApprovalReader(r.Context(), mc)
	var (
		out   approvalReadDTO
		found bool
	)
	err := mc.Data.View(reader.readContext(r.Context()), func(sc store.Scope) error {
		repo, err := sc.Ext(approvalKind)
		if err != nil {
			return err
		}
		rec, err := repo.Get(r.Context(), id)
		if err != nil {
			return err
		}
		pols, err := m.approvalPolicies(r.Context(), sc, approvalPolicySubject(rec))
		if err != nil {
			return err
		}
		if ok, err := reader.reads(r.Context(), sc, rec, pols); err != nil {
			return err
		} else if !ok {
			return store.ErrNotFound // another person's request reads as a missing one
		}
		found = true
		out, err = reader.view(r.Context(), sc, rec, now, pols, m.withSpendableUntil(toApprovalDTO(rec, now, liveRiskTier(pols, rec)), mc.Tenant))
		return err
	})
	if err != nil {
		writeStoreError(w, err)
		return
	}
	if !found {
		writeJSON(w, http.StatusNotFound, errorBody("not found"))
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// decisionDTO is one immutable entry of the action→human decision trail. It carries
// BOTH identities of the decider, for the reason core/auth.PersonRef states as a type
// and the Business emergency-grant lifecycle stores as a pair (activated_by + activated_by_user): they
// answer different questions and a two-person control needs both. Decider is WHICH
// CREDENTIAL decided — the provenance the trail must show — and DeciderUser is WHO
// decided, the stable person, the ONLY sound basis for counting humans.
//
// Serving only Decider was not a missing detail, it was an interface that made the
// correct check unwritable downstream: Actor() renders "user:<UserID>" for a session and
// "token:<CredID>" for a token, so one human holding both produces two strings, and every
// consumer that deduplicates them reports one person as a two-person quorum. The row has
// carried decider_user since the entity existed (schema.go, NOT NULL); this DTO simply
// stopped dropping it.
//
// What DeciderUser discloses, stated plainly rather than waved away: for a session
// principal it is already embedded in Decider, so nothing is added. For a USER-BOUND API
// token it is not — Decider reads "token:<CredID>" — so this field newly links that
// credential to the person behind it. That case is reachable: a user-bound token is
// refused only on a CRITICAL decision (AAL3, handleDecide below), so it can decide a
// lower-tier approval, which is exactly the "two credentials, one human" shape this trail
// has to make visible. The disclosure is deliberate and bounded: the endpoint is
// governance:approval:read, the same authority that can already list tokens and read the
// ledger, and without it no consumer can count humans at all.
//
// DeciderUser is empty only for a row no sanctioned writer can produce — handleDecide
// and claudeagents.go handleToolConfirmation both refuse a zero UserID. A consumer that
// counts HUMANS must treat that emptiness as "no person" (core/auth.PersonRef.Stable)
// and must never fall back to Decider, which would re-admit the defect.
type decisionDTO struct {
	Decision    string `json:"decision"`
	Scope       string `json:"scope,omitempty"`
	Decider     string `json:"decider"`
	DeciderUser string `json:"decider_user,omitempty"`
	DecidedAt   string `json:"decided_at,omitempty"`
	Note        string `json:"note,omitempty"`
}

func toDecisionDTO(rec model.Record) decisionDTO {
	return decisionDTO{
		Decision: rec.String(colDecision), Decider: rec.String(colDecider),
		Scope:       rec.String(colDecisionScope),
		DeciderUser: rec.String(colDeciderUser),
		DecidedAt:   rec.String(colDecidedAt), Note: rec.String(colNote),
	}
}

// handleListDecisions returns the immutable decision trail for a request — the
// action→human traceability view.
func (m *Module) handleListDecisions(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	id := model.ID(chi.URLParam(r, "id"))
	if id.IsZero() {
		writeJSON(w, http.StatusBadRequest, errorBody("invalid id"))
		return
	}
	// The trail of a request the caller may not read is empty, as that of one that does not exist.
	reader := m.requestApprovalCaller(r.Context(), mc)
	items, err := listApprovalDecisions(r.Context(), mc.Data, id, func(sc store.Scope) (bool, error) {
		repo, err := sc.Ext(approvalKind)
		if err != nil {
			return false, err
		}
		rec, err := repo.Get(r.Context(), id)
		if isNotFound(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		pols, err := m.approvalPolicies(r.Context(), sc, approvalPolicySubject(rec))
		if err != nil {
			return false, err
		}
		return reader.reads(r.Context(), sc, rec, pols)
	})
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, listResponse[decisionDTO]{Items: items})
}

// listApprovalDecisions reads one approval's decision trail inside the tenant
// the data handle is pinned to. REST and the in-process service share it; reads says,
// in the same transaction, whether the caller may read the request, and is nil for the engine.
func listApprovalDecisions(ctx context.Context, data approvalData, id model.ID, reads func(store.Scope) (bool, error)) ([]decisionDTO, error) {
	items := []decisionDTO{}
	err := data.View(ctx, func(sc store.Scope) error {
		if reads != nil {
			if ok, err := reads(sc); err != nil || !ok {
				return err
			}
		}
		repo, err := sc.Ext(decisionKind)
		if err != nil {
			return err
		}
		recs, err := listAll(ctx, repo, eq(colApprovalID, id.String()))
		if err != nil {
			return err
		}
		for _, rec := range recs {
			items = append(items, toDecisionDTO(rec))
		}
		return nil
	})
	return items, err
}

// handleDecide records one human decision. Admin-tier and self-audited. It is
// race-safe on Postgres: every decision re-counts within its transaction and
// commits under a version-checked update of the approval row, so a concurrent
// threshold crossing resolves to exactly one winner (the loser retries). SoD and
// the duplicate-decider guard key on the stable Principal.UserID (not the actor
// string a single human could vary across credentials), backed by the unique index.
type ApprovalDecisionRequest struct {
	Decision string `json:"decision"`
	Scope    string `json:"scope,omitempty"`
	OptionID string `json:"option_id,omitempty"`
	Note     string `json:"note,omitempty"`
	// SecretValue is accepted only on an approve decision for a session.request_secret
	// prompt. It is sealed directly into the encrypted SecretStore via secretRequestCapture
	// and cleared immediately; it is never stored in approval, decision, or audit records.
	SecretValue string `json:"secret_value,omitempty"`
	// ExpiresInSeconds, on an approval, is how long the grant lasts from this decision
	// (Business). It only shortens: the grant never outlasts the request's own window,
	// and with several approvers the earliest end wins.
	ExpiresInSeconds int64 `json:"expires_in_seconds,omitempty"`
}

// errNeedSecretCapture rolls back the decision transaction with zero writes so the
// secret can be sealed into the SecretStore outside governance's store transaction.
var errNeedSecretCapture = errors.New("secret request capture needed")

const maxSecretRequestValueLen = 8192

// approvalGrantWindowRequired refuses a chosen grant window below Business.
var approvalGrantWindowRequired = api.NewEditionRequired(license.EditionBusiness, "approval-grant-windows", "Approving for a time you choose")

type approvalDecisionError struct {
	Status  int
	Code    string
	Message string
	Cause   error
}

func (e approvalDecisionError) Error() string { return e.Message }

func (e approvalDecisionError) Unwrap() error { return e.Cause }

func (e approvalDecisionError) HTTPStatusCode() int { return e.Status }

// writeApprovalRefusal answers a refused decision. What the server could not read just now, the
// step-up policy or the data behind the caller's rights, is worth trying again: Retry-After says when.
func writeApprovalRefusal(w http.ResponseWriter, refusal approvalDecisionError) {
	if refusal.Code == "policy_unavailable" || refusal.Code == "rights_data_unavailable" {
		w.Header().Set("Retry-After", "5")
	}
	if refusal.Code != "" {
		writeJSON(w, refusal.Status, errorBodyCode(refusal.Code, refusal.Message))
	} else {
		writeJSON(w, refusal.Status, errorBody(refusal.Message))
	}
}

// handleDecide lets authorized reviewers approve or reject a pending request.
func (m *Module) handleDecide(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	id := model.ID(chi.URLParam(r, "id"))
	if id.IsZero() {
		writeJSON(w, http.StatusBadRequest, errorBody("invalid id"))
		return
	}
	var in ApprovalDecisionRequest
	if !decodeJSON(w, r, &in) {
		return
	}
	// The route asks governance:approval:write; deciding takes the admin permission or the
	// launcher. The probe is not the caller's act: a launcher's miss is not retained, an
	// approver's admission is, as on the admin route before the member door.
	ctx, launcherOnly := r.Context(), false
	approver := false
	if _, confined := mc.Principal.ConfinedWorkspaceIn(mc.Tenant); confined {
		// A person placed in a department decides the tool requests of the sessions they
		// launched, and only those: the queue is the organization's and has
		// no department, so a department administrator's approval right never reaches it
		// here. The request, its decision trail and the policies carry no lineage, so the
		// decision reads them with the engine's authority; launcherOnly keeps every other
		// request missing to this caller before anything about it is said.
		ctx, launcherOnly = api.EngineAuthority(ctx), true
	} else if approver = mc.Admits(auth.WithAuthorizationRecording(ctx, nil), permApprovalAdmin, auth.ResourceFor(permApprovalAdmin)); approver {
		mc.Admits(ctx, permApprovalAdmin, auth.ResourceFor(permApprovalAdmin))
	}
	out, err := m.decideApproval(ctx, mc.Data, mc, id, in, approver, launcherOnly)
	if err != nil {
		var refusal approvalDecisionError
		if errors.As(err, &refusal) {
			writeApprovalRefusal(w, refusal)
		} else {
			writeStoreError(w, err)
		}
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// approver reports that the caller holds governance:approval:admin; without it only the person
// who launched the session that asks decides (launcherOwnDecision, checked on the stored request).
// launcherOnly keeps the caller to the tool requests of the sessions they launched, whatever
// they may read, and to those their group was asked to decide: any other request answers as a
// missing one.
func (m *Module) decideApproval(ctx context.Context, data approvalData, mc api.ModuleContext, id model.ID, in ApprovalDecisionRequest, approver, launcherOnly bool) (Approval, error) {
	secretValue := in.SecretValue
	// Immediately clear SecretValue from the request struct so no downstream path can
	// serialize, record, or log it.
	in.SecretValue = ""
	decision := strings.ToLower(strings.TrimSpace(in.Decision))
	if decision != decisionApprove && decision != decisionReject {
		return Approval{}, approvalDecisionError{Status: http.StatusBadRequest, Message: "decision must be one of approve, reject"}
	}
	if secretValue != "" {
		if decision != decisionApprove {
			return Approval{}, approvalDecisionError{Status: http.StatusBadRequest, Message: "secret_value is only valid on an approve decision"}
		}
		if len(secretValue) > maxSecretRequestValueLen || !utf8.ValidString(secretValue) || strings.ContainsAny(secretValue, "\r\n\x00") {
			return Approval{}, approvalDecisionError{Status: http.StatusBadRequest, Message: "secret_value must be a single line of text"}
		}
	}
	if in.Scope != "" && (in.Scope != "session" || decision != decisionApprove) {
		return Approval{}, approvalDecisionError{Status: http.StatusBadRequest, Message: "scope must be session on an approval decision, or omitted for a single use"}
	}
	optionID := strings.TrimSpace(in.OptionID)
	if optionID != "" {
		if decision != decisionApprove {
			return Approval{}, approvalDecisionError{Status: http.StatusBadRequest, Message: "option_id is only valid on an approve decision"}
		}
		if !validApprovalOptionID(optionID) {
			return Approval{}, approvalDecisionError{Status: http.StatusBadRequest, Message: "invalid option_id"}
		}
	}
	if len(in.Note) > maxNoteLen {
		return Approval{}, approvalDecisionError{Status: http.StatusBadRequest, Message: "note too long"}
	}
	if in.ExpiresInSeconds != 0 {
		if decision != decisionApprove || in.ExpiresInSeconds < 0 || in.ExpiresInSeconds > maxSeconds {
			return Approval{}, approvalDecisionError{Status: http.StatusBadRequest, Message: "expires_in_seconds must be between 1 and 31536000, on an approval"}
		}
		edition := license.EditionCommunity
		if m.grantEdition != nil {
			edition = m.grantEdition()
		}
		if !license.EditionCovers(edition, license.EditionBusiness) {
			return Approval{}, approvalGrantWindowRequired
		}
	}
	if mc.Principal.UserID.IsZero() {
		return Approval{}, approvalDecisionError{Status: http.StatusForbidden, Message: "a stable user identity is required to decide; a system token cannot approve"}
	}
	// Only a person decides. Ask Olivares never does, even if its ceiling were
	// ever widened to the decision permission (docs/design/ask-olivares-agent-v1.md, D2).
	if mc.Principal.IsAskOrigin() {
		return Approval{}, approvalDecisionError{Status: http.StatusForbidden, Message: "Ask Olivares cannot decide an approval; a person decides it"}
	}
	in.Note = redact.Clean(in.Note)
	deciderUser := mc.Principal.UserID.String()
	asThemselves := decidesAsThemselves(mc.Principal)
	// Without governance:approval:read the caller reaches only its own sessions' tool
	// requests: any other answers as a missing one, before anything about it is said.
	// The probe is not the caller's act, and is not retained.
	ownOnly := launcherOnly || !approver && !mc.Admits(auth.WithAuthorizationRecording(ctx, nil), permApprovalRead, auth.ResourceFor(permApprovalRead))
	caller := m.approvalCaller(mc.Principal, approver)
	caller.asked = m.askedGroups(ctx, mc)

	bound, err := m.decisionBound(ctx, data, mc.Tenant, id)
	if err != nil {
		return Approval{}, err
	}
	// seen is the change record this approval was last checked against, when a policy
	// binds one: the transaction asks for the read once every cheap refusal has passed.
	var seen *changeRecordObservation
	secretCaptured := false
	for attempt := 0; attempt < maxDecisionRetries; attempt++ {
		var (
			out           approvalDTO
			clientErr     string
			clientErrCode string
			clientCode    int
			needRead      *changeRecordSpec
			now           model.Timestamp
			// replayed: this person's same decision was already recorded, and is answered
			// as it was, not recorded, counted or announced again.
			replayed bool
		)
		err := data.Mutate(ctx, func(sc store.Scope) error {
			appRepo, err := sc.Ext(approvalKind)
			if err != nil {
				return err
			}
			now = m.clock.Now()
			decRepo, err := sc.Ext(decisionKind)
			if err != nil {
				return err
			}
			rec, err := appRepo.Get(ctx, id)
			if err != nil {
				return err // ErrNotFound -> 404
			}
			if ownOnly && !launcherRequest(rec, deciderUser) && !caller.asked.in(rec) {
				return store.ErrNotFound
			}
			pols, err := m.approvalPolicies(ctx, sc, approvalPolicySubject(rec))
			if err != nil {
				return err
			}
			// What another person's session asks is a missing request to whoever may neither
			// read nor decide it, before anything about it is said.
			if ok, err := caller.acts(ctx, sc, rec, pols, approver); err != nil {
				return err
			} else if !ok {
				return store.ErrNotFound
			}
			others, err := caller.reach.othersDecide(ctx, sc, rec, pols)
			if err != nil {
				return err
			}
			// A decision sent again after its answer was lost (the transport failed once the
			// engine had recorded it) answers as the first did while the request still waits
			// for decisions: a person's decision counts once. Once the request is resolved, any
			// decision on it, this one again included, is refused with 409 below, as the
			// terminal state guard holds for every caller. Another decision by the same person
			// is still refused below.
			if deciderUser != "" && effectiveStatus(rec, now) == statusPending {
				prev, dup, err := findOne(ctx, decRepo, eq(colApprovalID, id.String()), eq(colDeciderUser, deciderUser))
				if err != nil {
					return err
				}
				if dup && prev.String(colDecision) == decision {
					out, replayed = toApprovalDTO(rec, now, liveRiskTier(pols, rec)), true
					return nil
				}
			}
			if in.Scope == "session" && !rec.Bool(colSessionScopeAllowed) {
				clientErr, clientCode = "session scope is not supported for this approval", http.StatusBadRequest
				return nil
			}
			var reviewRec approvalReviewRecord
			hasReviewRec := false
			if rawReview := rec.String(colApprovalReview); rawReview != "" {
				if err := json.Unmarshal([]byte(rawReview), &reviewRec); err == nil {
					hasReviewRec = true
				}
			}
			if decision == decisionApprove && hasReviewRec && len(reviewRec.Options) > 0 && optionID == "" {
				clientErr, clientCode = "option_id is required to approve a request that offers options", http.StatusBadRequest
				return nil
			}
			if optionID != "" {
				if !hasReviewRec || len(reviewRec.Options) == 0 {
					clientErr, clientCode = "option_id is not supported for this approval", http.StatusBadRequest
					return nil
				}
				matchedOpt := false
				for _, opt := range reviewRec.Options {
					if opt.ID == optionID {
						matchedOpt = true
						break
					}
				}
				if !matchedOpt {
					clientErr, clientCode = "option_id must match one of the approval's offered options", http.StatusBadRequest
					return nil
				}
				if reviewRec.SelectedOption != "" && reviewRec.SelectedOption != optionID {
					clientErr, clientCode = "another approver already selected a different option for this request", http.StatusConflict
					return nil
				}
			}
			if eff := effectiveStatus(rec, now); eff != statusPending {
				clientErr, clientCode = "approval is "+eff+"; no decision can be recorded", http.StatusConflict
				if rec.Bool(colClosedByRestart) {
					clientErr = closedByRestartRefusal
				}
				return nil
			}
			if refusal := askDeciderRefusal(rec, signedInPerson(mc.Principal)); refusal != "" {
				clientErr, clientCode = refusal, http.StatusForbidden
				return nil
			}
			// SEPARATION OF DUTY, decided on the PERSON. AcceptWhenUndetermined here and
			// only here: a request opened by automation has no person behind it, and
			// refusing every decision on it would break the ordinary machine-opens /
			// human-approves flow. That is safe ONLY because the two-person guarantee is
			// carried by the QUORUM below, which counts people and refuses to count an
			// unattributable party at all — the two halves have opposite policies for the
			// same undetermined case, and each says why.
			//
			// The guard is `!ok` ALONE, and that is load-bearing. It used to read
			// `!ok && verdict == PersonSame`, which silently narrowed the refusal to one
			// named verdict: when PersonSameCredential was split out of PersonSame, a
			// request whose person was never recorded but whose actor string is the
			// decider's own walked straight past it and self-approved. Under
			// AcceptWhenUndetermined, `!ok` is true for exactly the verdicts that mean
			// "knowably one party", so asking TwoDistinctPeople whether to refuse — rather
			// than re-deciding from the verdict — is the whole rule. The verdict is read
			// only to phrase the message.
			deciderRef := auth.PersonRef{User: deciderUser, Actor: mc.Principal.Actor()}
			launcherAsks := launcherRequest(rec, deciderUser)
			asApprover := approver && (others || launcherAsks)
			// One of the people of the group the request was escalated to decides it as an
			// approver does. Never the person launched_by names: for the launcher of a
			// session the rule is launcherOwnDecision.
			byGroup := false
			if !asApprover {
				if byGroup, err = caller.asked.decides(rec, deciderUser); err != nil {
					return err
				}
			}
			if !asApprover && !byGroup && !launcherOwnDecision(rec, deciderRef, asThemselves, pols) {
				switch {
				case launcherAsks && !asThemselves:
					clientErr = "a token, or a session's or an agent's credential, never answers what a session asks; the person who launched it decides in their own signed-in session"
				case launcherAsks && !others:
					clientErr = "an approval policy covers this request, and nobody else may read what a session in your own folder asks, so nobody can approve it; start the session in a folder of the organization"
				case launcherAsks:
					clientErr = "an approval policy covers this request: someone with approval rights other than the person who launched the session decides it"
				default:
					clientErr = "someone with approval rights, or the person who launched the session that asks, decides this request"
				}
				clientCode = http.StatusForbidden
				return nil
			}
			if refusal := separationOfDutyRefusal(rec, deciderRef, pols); refusal != "" {
				clientErr, clientCode = refusal, http.StatusForbidden
				return nil
			}
			if _, dup, err := findOne(ctx, decRepo, eq(colApprovalID, id.String()), eq(colDeciderUser, deciderUser)); err != nil {
				return err
			} else if dup {
				clientErr, clientCode = "this user has already decided this request", http.StatusConflict
				return nil
			}
			// re-derive the LIVE risk tier at the decision point, in the
			// same transaction (a pre-check outside it would race a policy
			// change), from the policies read above. Derived BEFORE the decision
			// insert so an under-assured decision is refused without leaving a
			// decision row behind.
			tier := liveRiskTier(pols, rec)
			// A policy that requires someone other than the launcher: the person
			// who launched the session that proposed this change does not approve
			// it (rejecting is the safe direction and stays open to them).
			// Re-derived live like the tier, from the launcher the request
			// recorded; a launcher the request never named excludes no one.
			if launcher := rec.String(colLaunchedBy); decision == decisionApprove && launcher != "" &&
				requiresOtherThanLauncher(pols, rec.String(colAction), rec.String(colSubjectKind), rec.String(colChangeClass)) {
				if distinct, _ := auth.TwoDistinctPeople(auth.PersonRefFromActor(launcher), deciderRef, auth.AcceptWhenUndetermined); !distinct {
					clientErr = "separation of duty: the person who launched this session cannot approve its change"
					if rec.String(colApprovalSessionRef) == "" && rec.String(colChangeClass) == "" {
						clientErr = "separation of duty: the person behind this request cannot approve it"
					}
					clientCode = http.StatusForbidden
					return nil
				}
			}
			// a CRITICAL decision is a privileged human act — it demands a
			// session whose hardware step-up (WebAuthn/PIV) is fresh. Tokens
			// carry no human assurance (AAL 0) and are equally refused. The
			// floor lives HERE in the engine, not in ABAC policy: it holds
			// whatever an organization has written there.
			if (tier == RiskTierCritical || rec.String(colAction) == "sessions.run.launch") && !auth.StepUpSatisfied(ctx, mc.Principal) {
				refusal := auth.StepUpRefusal(ctx, mc.Principal)
				if errors.Is(refusal, auth.ErrRightsDataUnavailable) {
					clientErr, clientErrCode, clientCode = auth.RightsDataUnavailableSentence, "rights_data_unavailable", http.StatusServiceUnavailable
					return nil
				}
				if errors.Is(refusal, auth.ErrStepUpPolicyUnavailable) {
					clientErr, clientErrCode, clientCode = auth.StepUpPolicyUnavailableSentence, "policy_unavailable", http.StatusServiceUnavailable
					return nil
				}
				clientErr = "a critical decision needs the administrative step-up this deployment requires; complete it and retry"
				clientErrCode, clientCode = "step_up_required", http.StatusForbidden
				return nil
			}
			// A policy bound to a change record: approving needs the record in an approved
			// state now. The transaction cannot read it, so it rolls back to ask, and runs
			// again with what was seen; a policy that changed meanwhile asks again. Only now,
			// after every refusal above, so a request that would be refused anyway never
			// reaches the change system. A rejection is the safe direction and never reads.
			if decision == decisionApprove {
				switch live := liveChangeRecord(pols, rec); {
				case live == nil:
					seen = nil
				case !changeRecordCovers(live, seen, now):
					needRead = live
					return errChangeRecordRead
				}
			}
			isSecretReq := rec.String(colAction) == ActionSessionRequestSecret && rec.String(colSubjectKind) == SubjectKindSessionSecretRequest
			if !isSecretReq && secretValue != "" {
				clientErr, clientCode = "secret_value is not supported for this approval", http.StatusBadRequest
				return nil
			}
			if isSecretReq && decision == decisionApprove && !secretCaptured {
				if strings.TrimSpace(secretValue) == "" {
					clientErr, clientCode = "secret_value is required to provide a requested secret", http.StatusBadRequest
					return nil
				}
				m.mu.Lock()
				captureFn := m.secretRequestCapture
				m.mu.Unlock()
				if captureFn == nil {
					clientErr, clientCode = "secret capture is unavailable on this node", http.StatusServiceUnavailable
					return nil
				}
				return errNeedSecretCapture
			}
			// Insert the decision (append-only; the unique index backstops a same-user race).
			if _, err := decRepo.Create(ctx, model.Record{
				colApprovalID: id.String(), colDecision: decision, colDecider: mc.Principal.Actor(),
				colDeciderUser: deciderUser, colNote: in.Note, colDecidedAt: now.String(),
				colDecisionScope: in.Scope,
			}); err != nil {
				return err // unique-race -> ErrConflict -> retry, where the pre-check returns 409
			}
			// Re-count within the same transaction (sees the just-inserted row).
			decs, err := listAll(ctx, decRepo, eq(colApprovalID, id.String()))
			if err != nil {
				return err
			}
			// COUNT PEOPLE, NOT ROWS. This is the counter every other quorum in the
			// estate is downstream of, and it crossed the threshold on row count. The
			// unique index is (tenant, approval, decider_user), which admits ONE row
			// whose decider_user is EMPTY — a credential with no person behind it — and
			// that row counted as an approver. One human plus one system token reached
			// "two distinct approvers" and opened the approval every downstream counter
			// then trusts.
			//
			// RefuseWhenUndetermined is implicit in the shape: DistinctPeople never folds
			// an unattributable party into the total. It is reported separately so the
			// trail can say what was seen rather than quietly dropping it.
			approvers := make([]auth.PersonRef, 0, len(decs))
			reject := 0
			for _, d := range decs {
				switch d.String(colDecision) {
				case decisionApprove:
					approvers = append(approvers, auth.PersonRef{User: d.String(colDeciderUser), Actor: d.String(colDecider)})
				case decisionReject:
					// A rejection is the SAFE direction — it denies. An unattributable
					// party may stop an action; it may not authorize one.
					reject++
				}
			}
			approve, unattributable := auth.DistinctPeople(approvers)
			required := rec.Int(colRequiredApproval)
			if required < 1 {
				required = 1
			}
			// re-apply the CRITICAL dual-authorization floor at the
			// threshold crossing — a request created before this control (or
			// before a policy made its action critical) can never cross to
			// approved with a single human (deny-closed).
			required = actionApprovalFloor(rec.String(colAction), required, tier)
			if required > bound && boundedByPeople(rec.String(colAction), rec.String(colRequestedByUser), rec.String(colApprovalOrigin), rec.String(colPolicyRef)) {
				required = bound
			}
			newStatus := statusPending
			switch {
			case reject > 0:
				newStatus = statusRejected
			case int64(approve) >= required:
				newStatus = statusApproved
			}
			rec[colApproveCount], rec[colRejectCount], rec[colStatus] = int64(approve), int64(reject), newStatus
			if seen != nil {
				// Pin the record the approvers saw: a spend checks this one, whatever the
				// policy says by then.
				pin, merr := json.Marshal(seen.spec)
				if merr != nil {
					return merr
				}
				rec[colChangeRecord] = string(pin)
			}
			// Materialize the floored threshold so the stored row (and every DTO
			// derived from it) agrees with the bar actually being enforced.
			rec[colRequiredApproval] = required
			if newStatus != statusPending {
				rec[colDecidedAt] = now.String()
			}
			if decision == decisionApprove && in.ExpiresInSeconds > 0 {
				rec[colGrantExpiresAt] = grantEnd(rec, now, in.ExpiresInSeconds).String()
			}
			if optionID != "" && hasReviewRec {
				reviewRec.SelectedOption = optionID
				encodedReview, merr := json.Marshal(reviewRec)
				if merr != nil {
					return merr
				}
				rec[colApprovalReview] = string(encodedReview)
			}
			rec, err = appRepo.Update(ctx, rec) // version-checked: serializes the threshold crossing
			if err != nil {
				return err // ErrConflict -> retry
			}
			out = toApprovalDTO(rec, now, tier)
			meta := map[string]any{"decision": decision, "status": newStatus, "risk_tier": string(tier), "distinct_approvers": approve, "as_launcher": !approver && !byGroup}
			if byGroup {
				meta["fallback_group"] = rec.String(colEscalatedGroup)
			}
			if in.Scope != "" {
				meta["scope"] = in.Scope
			}
			if end := rec.String(colGrantExpiresAt); end != "" {
				meta["grant_expires_at"] = end
			}
			if seen != nil {
				meta["change_record"] = seen.meta()
			}
			if unattributable > 0 {
				// Recorded, not dropped: an approval carrying decisions no person stands
				// behind is a fact an auditor must be able to see, even though those
				// decisions did not count toward the threshold.
				meta["unattributable_decisions"] = unattributable
			}
			return auditEvent(ctx, sc, mc, "governance.approval.decision", approvalKind, id, meta)
		})
		if errors.Is(err, errChangeRecordRead) {
			read, _, verr := m.verifyChangeRecord(ctx, mc.Tenant, *needRead)
			if verr != nil {
				m.recordChangeRecordRefusal(ctx, data, mc, id, "decision", *needRead, read, verr)
				return Approval{}, verr
			}
			seen = read
			continue
		}
		if errors.Is(err, errNeedSecretCapture) {
			m.mu.Lock()
			captureFn := m.secretRequestCapture
			m.mu.Unlock()
			if captureFn == nil {
				return Approval{}, approvalDecisionError{Status: http.StatusServiceUnavailable, Message: "secret capture is unavailable on this node"}
			}
			if cerr := captureFn(ctx, mc.Tenant, mc.Principal, id.String(), secretValue); cerr != nil {
				var refusal approvalDecisionError
				if errors.As(cerr, &refusal) {
					return Approval{}, refusal
				}
				var sc interface{ HTTPStatusCode() int }
				if errors.As(cerr, &sc) {
					return Approval{}, approvalDecisionError{Status: sc.HTTPStatusCode(), Message: cerr.Error()}
				}
				return Approval{}, approvalDecisionError{Status: http.StatusBadRequest, Message: cerr.Error()}
			}
			secretValue = ""
			secretCaptured = true
			continue
		}
		if clientErr != "" {
			return Approval{}, approvalDecisionError{Status: clientCode, Code: clientErrCode, Message: clientErr}
		}
		if err != nil {
			if isConflict(err) {
				seen = nil // a conflict can follow a state change: never reuse it
				continue   // version/unique race: reload and re-evaluate
			}
			return Approval{}, err
		}
		if out.Status != statusPending && !replayed {
			m.emitApprovalResolved(ctx, mc.Tenant, out)
		}
		return out, nil
	}
	return Approval{}, approvalDecisionError{Status: http.StatusConflict, Message: "decision conflicted repeatedly; please retry"}
}

// grantEnd is when the grant ends after an approval for window seconds at now: the
// earliest of that, the request's own expiry and an end an earlier approver chose.
func grantEnd(rec model.Record, now model.Timestamp, window int64) model.Timestamp {
	end := model.NewTimestamp(now.Time().Add(time.Duration(window) * time.Second))
	for _, col := range []string{colExpiresAt, colGrantExpiresAt} {
		if t, ok := tsValue(rec, col); ok && t.Before(end) {
			end = t
		}
	}
	return end
}

// handleCancel cancels a pending request. Write-tier; allowed only to the original
// requester (stable UserID) or a tenant admin/owner. Self-audited.
func (m *Module) handleCancel(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	id := model.ID(chi.URLParam(r, "id"))
	if id.IsZero() {
		writeJSON(w, http.StatusBadRequest, errorBody("invalid id"))
		return
	}
	out, err := m.cancelApproval(r.Context(), mc.Data, mc, id)
	if err != nil {
		var refusal approvalDecisionError
		if errors.As(err, &refusal) {
			writeJSON(w, refusal.Status, errorBody(refusal.Message))
		} else {
			writeStoreError(w, err)
		}
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// cancelApproval withdraws a pending request or revokes an approved session allowance.
// Other terminal decisions remain immutable.
func (m *Module) cancelApproval(ctx context.Context, data approvalData, mc api.ModuleContext, id model.ID) (Approval, error) {
	if id.IsZero() {
		return Approval{}, approvalDecisionError{Status: http.StatusBadRequest, Message: "invalid id"}
	}
	now := m.clock.Now()
	var out Approval
	// Asked before the writer opens: the admission seam may read grants from the same store.
	// A session never inherits the human admin bypass, so it is not asked.
	tenantAdmin := mc.Principal.SessionIdentity == "" && mc.Admits(ctx, permApprovalAdmin, auth.ResourceFor(permApprovalAdmin))
	caller := m.approvalCaller(mc.Principal, tenantAdmin)
	err := data.Mutate(ctx, func(sc store.Scope) error {
		repo, err := sc.Ext(approvalKind)
		if err != nil {
			return err
		}
		rec, err := repo.Get(ctx, id)
		if err != nil {
			return err
		}
		pols, err := m.approvalPolicies(ctx, sc, approvalPolicySubject(rec))
		if err != nil {
			return err
		}
		if ok, err := caller.acts(ctx, sc, rec, pols, tenantAdmin); err != nil {
			return err
		} else if !ok {
			return store.ErrNotFound
		}
		if !canCancel(mc, rec, tenantAdmin) {
			return approvalDecisionError{Status: http.StatusForbidden, Message: "only the requester or a tenant admin may cancel this request"}
		}
		out = toApprovalDTO(rec, now, liveRiskTier(pols, rec))
		sessionGrant := false
		if out.Status == statusApproved && rec.Bool(colSessionScopeAllowed) {
			sessionGrant, err = sessionDecisionsAllow(ctx, sc, id)
			if err != nil {
				return err
			}
		}
		if out.Status != statusPending && !sessionGrant {
			return approvalDecisionError{Status: http.StatusConflict, Message: "approval is " + out.Status + "; it cannot be canceled"}
		}
		rec[colStatus] = statusCanceled
		rec[colDecidedAt] = now.String()
		rec, err = repo.Update(ctx, rec)
		if err != nil {
			return err
		}
		out = toApprovalDTO(rec, now, liveRiskTier(pols, rec))
		actor, kind := mc.Principal.Actor(), mc.Principal.ActorKind()
		if mc.Principal.SessionIdentity != "" {
			actor, kind = "session:"+mc.Principal.SessionIdentity, model.ActorAgent
		}
		var meta map[string]any
		if sessionGrant {
			meta = map[string]any{"scope": "session"}
		}
		_, err = sc.Audit().Append(ctx, model.AuditDraft{
			Actor: actor, ActorKind: kind, Action: "governance.approval.cancel",
			TargetKind: approvalKind, TargetID: id, Meta: meta,
		})
		return err
	})
	if err == nil {
		m.emitApprovalResolved(ctx, mc.Tenant, out)
	}
	return out, err
}

// findingApprovalReplayDenied is emitted when an already-consumed approval is
// re-presented by a DIFFERENT caller — a would-replay of a single-use human
// decision (F-02).
const findingApprovalReplayDenied = "governance_approval_replay_denied"

// consumeIdempotencyWindow bounds result-idempotency to a SHORT transport-retry horizon
// (F-02). After the first consume, a re-consume by the SAME caller re-obtains its
// grant ONLY within this window — a genuine transport retry (a network hiccup on the hook
// round-trip) happens in seconds. Past it the single-use approval is SPENT and any consume
// (even by the same caller) is a would-replay DENY, so one human approval can never
// re-authorize a DEFERRED re-execution hours later under its ~24h validity — exactly the
// re-execution F-02 must prevent. It is deliberately short; the outer time-box (expires_at)
// and the strict single-use of a transport-id-less call are the other two legs of the
// single-use guarantee.
const consumeIdempotencyWindow = 2 * time.Minute

// consumeApprovalRequest is the bridge's single-use CONSUME of an approved
// request (F-02). ConsumerID is the stable id of the exact caller claiming
// the grant — the Claude Code tool_use_id for a governed tool-call — so the engine
// can tell a legitimate transport retry of the SAME call (idempotent re-grant)
// apart from a NEW call reusing an already-spent approval (would-replay).
type consumeApprovalRequest struct {
	ConsumerID    string `json:"consumer_id"`
	PolicyVersion string `json:"policy_version,omitempty"`
	// WorkspaceDir is an internal-only caller workspace scope (never decoded from wire input).
	// When set, consume drift verification checks that it matches the stored baseline's bound directory.
	WorkspaceDir string `json:"-"`
}

// handleConsumeApproval is the single-use spend of an APPROVED request (F-02). A human approval is a ONE-SHOT authorization, not a 24h reusable pass:
// the FIRST caller to consume it (identified by ConsumerID = the tool_use_id) wins
// and is recorded on the row; a re-consume by that SAME caller is idempotent (a
// legitimate transport retry re-obtains its grant — it does NOT re-authorize); a
// consume by ANY OTHER caller is a would-replay DENIED, recorded to the signed
// ledger and surfaced as a finding. This separates result-idempotency (safe) from
// permission-reuse (prohibited), the exact confusion F-02 exploited. Write-tier
// (the bridge's editor-scoped service token). It is deny-closed on every edge: a
// non-approved (pending/expired/rejected/canceled) request cannot be consumed, and
// an atomic version-checked update serializes concurrent first-consumers so exactly
// one wins.
func (m *Module) handleConsumeApproval(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	id := model.ID(chi.URLParam(r, "id"))
	if id.IsZero() {
		writeJSON(w, http.StatusBadRequest, errorBody("invalid id"))
		return
	}
	var in consumeApprovalRequest
	if !decodeJSON(w, r, &in) {
		return
	}
	in.ConsumerID = strings.TrimSpace(in.ConsumerID)
	if in.ConsumerID == "" {
		writeJSON(w, http.StatusBadRequest, errorBody("consumer_id is required (single-use consume cannot be keyed without it)"))
		return
	}
	// consumer_id rides the immutable audit Meta and the row, so it must be a short,
	// non-credential identifier — the same minimal-data guard the other fields get.
	if len(in.ConsumerID) > maxMatchLen || len(in.PolicyVersion) > maxMatchLen {
		writeJSON(w, http.StatusBadRequest, errorBody("consumer_id and policy_version must be short identifiers"))
		return
	}
	if containsInlineCredential(in.ConsumerID) || containsInlineCredential(in.PolicyVersion) {
		writeJSON(w, http.StatusBadRequest, errorBody("consumer_id must not contain a credential"))
		return
	}

	// The grant of what another person's session asked is a missing one to whoever may neither
	// read nor decide it, asked in the spend's own transaction. The engine's consumers act for
	// the session and pass no such question.
	caller := m.requestApprovalCaller(r.Context(), mc)
	reached := func(ctx context.Context, sc store.Scope) error {
		repo, err := sc.Ext(approvalKind)
		if err != nil {
			return err
		}
		rec, err := repo.Get(ctx, id)
		if err != nil {
			return err // ErrNotFound -> 404
		}
		pols, err := m.approvalPolicies(ctx, sc, approvalPolicySubject(rec))
		if err != nil {
			return err
		}
		if ok, err := caller.acts(ctx, sc, rec, pols, caller.canDecide); err != nil {
			return err
		} else if !ok {
			return store.ErrNotFound
		}
		return nil
	}
	resp, err := m.consumeApprovalAndAct(r.Context(), mc.Data, mc, id, in, reached, nil)
	if err != nil {
		var refusal approvalDecisionError
		if errors.As(err, &refusal) {
			writeJSON(w, refusal.Status, errorBodyCode(refusal.Code, refusal.Message))
			return
		}
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

type ApprovalConsumption struct {
	Granted    bool   `json:"granted"`
	Replay     bool   `json:"replay,omitempty"`
	Status     string `json:"status"`
	ConsumedBy string `json:"consumed_by,omitempty"`
}

func (m *Module) consumeApproval(ctx context.Context, data approvalData, mc api.ModuleContext, id model.ID, in consumeApprovalRequest) (ApprovalConsumption, error) {
	return m.consumeApprovalAndAct(ctx, data, mc, id, in, nil, nil)
}

// approvalSpendPrepare acquires a consumer's transaction fence before the spend
// reads any protected repository. approvalAct runs after the spend and its ledger
// entry, in that same transaction. An error rolls back both the spend and the act.
type approvalSpendPrepare func(context.Context, store.Scope) error
type approvalAct func(context.Context, store.Scope, model.Record) error

// consumeApprovalAndAct is the one approval-spend path. Consumers that act on an
// approved grant pass their act here rather than reading its status themselves.
func (m *Module) consumeApprovalAndAct(ctx context.Context, data approvalData, mc api.ModuleContext, id model.ID, in consumeApprovalRequest, prepare approvalSpendPrepare, act approvalAct) (ApprovalConsumption, error) {
	// seen is the change record the first spend was last checked against: the transaction
	// asks for the read only when it is about to spend an approved, unspent grant.
	var seen *changeRecordObservation
	var verifiedDrift *WorkspaceDriftReceipt
	for attempt := 0; attempt < maxDecisionRetries; attempt++ {
		var now model.Timestamp
		var (
			resp        ApprovalConsumption
			emitReplay  bool
			replayScope string
			needRead    *changeRecordSpec
			needDrift   *workspaceDriftCheck
		)
		err := data.Mutate(ctx, func(sc store.Scope) error {
			if prepare != nil {
				if err := prepare(ctx, sc); err != nil {
					return err
				}
			}
			now = m.clock.Now()
			repo, err := sc.Ext(approvalKind)
			if err != nil {
				return err
			}
			rec, err := repo.Get(ctx, id)
			if err != nil {
				return err // ErrNotFound -> 404
			}
			eff := effectiveStatus(rec, now)
			if eff != statusApproved {
				// Only an effective-approved request is a spendable grant. Pending/
				// expired/rejected/canceled all deny-closed here (never a silent grant).
				resp = ApprovalConsumption{Granted: false, Status: eff}
				return nil
			}
			// F5 freshness re-anchor: effectiveStatus stops applying the time-box once a
			// request is stored-approved, so a stale-but-approved row no sweep has touched could
			// still be spent long after its window. Re-anchor here — an approved grant past its
			// expiry ceiling is NOT spendable (a direct consume must honor the same outer
			// time-box the pending state did). Cheap: one compare on the already-loaded row. The
			// bridge already refuses to reuse a stale grant (internal/approvalbridge withinGrant); this
			// is the defense-in-depth backstop for a direct consume that skips it.
			if exp, ok := tsValue(rec, colExpiresAt); ok && !now.Before(exp) {
				resp = ApprovalConsumption{Granted: false, Status: statusExpired}
				return nil
			}

			pols, err := m.approvalPolicies(ctx, sc, approvalPolicySubject(rec))
			if err != nil {
				return err
			}
			tier := liveRiskTier(pols, rec)
			if approvalGrantStatus(rec, now, tier) != statusApproved {
				resp = ApprovalConsumption{Granted: false, Status: statusExpired}
				return nil
			}
			// These grants authorize an act in this transaction, never a standalone spend.
			if act == nil && (rec.String(colAction) == ksReenableAction || strings.HasPrefix(rec.String(colAction), guardianApprovalPrefix)) {
				return approvalDecisionError{Status: http.StatusConflict, Code: "approval_act_required",
					Message: "This approval can only be spent by its protected action."}
			}
			prior := rec.String(colConsumedBy)
			switch prior {
			case "":
				// A grant decided under a change record is spent only while that record, the
				// one the approvers saw, still allows the change. An outage refuses this spend
				// and revokes nothing; a record that no longer allows it revokes the grant.
				switch want, werr := spendChangeRecord(pols, rec); {
				case werr != nil:
					return approvalDecisionError{Status: http.StatusServiceUnavailable, Code: codeChangeRecordUnavailable,
						Message: "The change record this approval was decided under cannot be read, so it cannot be spent."}
				case want == nil:
					seen = nil
				case !changeRecordCovers(want, seen, now):
					if retryAt := m.changeRecordHeld(endpointForChangeRecord(mc.Tenant, *want), now); !retryAt.IsZero() {
						needRead = want
						return unavailableChangeRecord(*want, "the "+want.System+" destination did not answer recently; it is read again after "+retryAt.UTC().Format(time.RFC3339))
					}
					needRead = want
					return errChangeRecordRead
				default:
					m.changeRecordOutages.Delete(endpointForChangeRecord(mc.Tenant, *want))
				}
				if baseline := rec.String(colWorkspaceSnapshot); baseline != "" {
					wsDir := strings.TrimSpace(in.WorkspaceDir)
					if wsDir == "" {
						wsDir = extractBaselineWorkspaceDir(baseline)
					}
					if m.workspaceDrift == nil {
						needDrift = &workspaceDriftCheck{
							approvalID:   id.String(),
							workspaceDir: wsDir,
							baselineJSON: []byte(baseline),
						}
						return errWorkspaceDriftGuardUnavailable
					}
					if !verifiedDrift.matches(id.String(), baseline) {
						needDrift = &workspaceDriftCheck{
							approvalID:   id.String(),
							workspaceDir: wsDir,
							baselineJSON: []byte(baseline),
						}
						return errWorkspaceDriftCheck
					}
				}
				// FIRST consume: bind the grant to this caller under a version-checked
				// update that serializes concurrent first-consumers to exactly one winner.
				rec[colConsumedBy] = in.ConsumerID
				rec[colConsumedAt] = now.String()
				rec, err = repo.Update(ctx, rec)
				if err != nil {
					return err // ErrConflict -> retry (a concurrent consumer won)
				}
				resp = ApprovalConsumption{Granted: true, Status: eff, ConsumedBy: in.ConsumerID}
				meta := map[string]any{"consumer_id": in.ConsumerID, "policy_version": in.PolicyVersion}
				if seen != nil {
					meta["change_record"] = seen.meta()
				}
				if verifiedDrift != nil {
					driftMeta := verifiedDrift.auditMeta(id.String(), "")
					meta["workspace_drift"] = driftMeta
					if err := auditEvent(ctx, sc, mc, "governance.approval.workspace_drift_verified", approvalKind, id, driftMeta); err != nil {
						return err
					}
				}
				if err := auditEvent(ctx, sc, mc, "governance.approval.consume", approvalKind, id, meta); err != nil {
					return err
				}
				if act != nil {
					return act(ctx, sc, rec)
				}
				return nil
			case in.ConsumerID:
				// Result-idempotency, bounded to a SHORT transport-retry window (F-02):
				// the SAME caller re-obtains its grant only while the retry horizon is open — a
				// genuine transport retry re-reads its grant without re-authorizing (no state
				// change, no new ledger event). Past the window the single-use approval is SPENT:
				// a re-consume (even by the same caller) is a would-replay DENY, so one human
				// approval can never re-authorize a DEFERRED re-execution hours later.
				if consumedFresh(rec, now) {
					if act != nil {
						// An act-bound consumer must not mistake an idempotent spend for an
						// act that committed. Its caller retires or reconciles this outcome.
						resp = ApprovalConsumption{Granted: false, Replay: true, Status: eff, ConsumedBy: prior}
						return nil
					}
					resp = ApprovalConsumption{Granted: true, Status: eff, ConsumedBy: prior}
					return nil
				}
				resp = ApprovalConsumption{Granted: false, Replay: true, Status: eff, ConsumedBy: prior}
				emitReplay, replayScope = true, rec.String(colAction)
				return auditEvent(ctx, sc, mc, "governance.approval.replay_denied", approvalKind, id, map[string]any{
					"consumer_id": in.ConsumerID, "consumed_by": prior, "policy_version": in.PolicyVersion,
				})
			default:
				// Permission-reuse: a DIFFERENT caller is trying to spend an approval
				// already consumed — a would-replay. Deny-closed + signed-ledger evidence.
				resp = ApprovalConsumption{Granted: false, Replay: true, Status: eff, ConsumedBy: prior}
				emitReplay, replayScope = true, rec.String(colAction)
				return auditEvent(ctx, sc, mc, "governance.approval.replay_denied", approvalKind, id, map[string]any{
					"consumer_id": in.ConsumerID, "consumed_by": prior, "policy_version": in.PolicyVersion,
				})
			}
		})
		if errors.Is(err, errChangeRecordRead) {
			read, final, verr := m.verifyChangeRecord(ctx, mc.Tenant, *needRead)
			switch {
			case verr == nil:
				seen = read
				continue
			case final:
				revoked, rerr := m.revokeForChangeRecord(ctx, data, mc, id, read, verr)
				if isConflict(rerr) {
					continue // a concurrent writer moved the row: look at it again
				}
				if act != nil && rerr == nil {
					return revoked, verr
				}
				return revoked, rerr
			}
			if read == nil {
				// The system did not answer: wait before the next read, and write the outage
				// to the ledger once, not once per sweep.
				m.noteChangeRecordOutage(endpointForChangeRecord(mc.Tenant, *needRead), m.clock.Now())
				m.recordChangeRecordOutage(ctx, data, mc, id, *needRead, verr)
				return ApprovalConsumption{}, verr
			}
			m.recordChangeRecordRefusal(ctx, data, mc, id, "spend", *needRead, read, verr)
			return ApprovalConsumption{}, verr
		}
		if errors.Is(err, errWorkspaceDriftGuardUnavailable) {
			rec := WorkspaceDriftReceipt{
				Drifted:    true,
				Outcome:    workspaceDriftOutcomeBlocked,
				Coverage:   workspaceDriftCoverageNone,
				ErrorClass: "guard_unavailable",
			}
			m.recordWorkspaceDriftConsumeBlocked(ctx, data, mc, id, rec, in, "guard_unavailable")
			return ApprovalConsumption{Granted: false, Status: statusApproved}, approvalDecisionError{
				Status:  http.StatusConflict,
				Code:    codeWorkspaceDriftBlocked,
				Message: "Workspace drift verification is unavailable; approval cannot be executed.",
				Cause:   errWorkspaceDriftGuardUnavailable,
			}
		}
		if errors.Is(err, errWorkspaceDriftCheck) && needDrift != nil {
			receipt, verr := m.workspaceDrift.VerifyBeforeConsume(ctx, mc.Tenant, needDrift.approvalID, needDrift.workspaceDir, needDrift.baselineJSON)
			if verr != nil || receipt.Drifted || receipt.Outcome != workspaceDriftOutcomeVerified {
				receipt.Drifted = true
				receipt.Outcome = workspaceDriftOutcomeBlocked
				errClass := receipt.ErrorClass
				if errClass == "" {
					if verr != nil {
						errClass = classifyGovernanceDriftError(verr)
					} else {
						errClass = "drifted"
					}
				}
				m.recordWorkspaceDriftConsumeBlocked(ctx, data, mc, id, receipt, in, errClass)
				return ApprovalConsumption{Granted: false, Status: statusApproved}, approvalDecisionError{
					Status:  http.StatusConflict,
					Code:    codeWorkspaceDriftBlocked,
					Message: workspaceDriftRefusalMessage(receipt, verr),
					Cause:   verr,
				}
			}
			receipt.approvalID = id.String()
			receipt.baselineRaw = string(needDrift.baselineJSON)
			verifiedDrift = &receipt
			continue
		}
		if err != nil {
			if needRead != nil {
				m.recordChangeRecordOutage(ctx, data, mc, id, *needRead, err)
			}
			if isConflict(err) {
				seen = nil          // a conflict can follow a state change: never reuse it
				verifiedDrift = nil // re-verify workspace drift against the reloaded row
				continue            // version race on the first-consume: reload and re-evaluate
			}
			return ApprovalConsumption{}, err
		}
		if emitReplay {
			m.emitApprovalReplayFinding(ctx, mc.Tenant, id.String(), replayScope)
		}
		return resp, nil
	}
	return ApprovalConsumption{}, store.ErrConflict
}

// emitApprovalReplayFinding surfaces a would-replay denial (F-02) on the
// notification rail: an already-consumed single-use human approval was re-presented
// by another caller. Minimal data — the approval id rides SubjectRef, the action
// scope is hashed into DetailHash with the kind (docs/SECURITY-HARDENING.md), mirroring
// emitApprovalFinding.
func (m *Module) emitApprovalReplayFinding(ctx context.Context, tenant model.TenantID, approvalID, action string) {
	if m.host == nil {
		return
	}
	sum := sha256.Sum256([]byte(findingApprovalReplayDenied + "|" + approvalID + "|" + action))
	finding := sdkmodel.FindingReport{
		Kind:        findingApprovalReplayDenied,
		Severity:    sdkmodel.SeverityHigh,
		SubjectKind: "approval",
		SubjectRef:  approvalID,
		Title:       "Would-replay denied — a spent single-use human approval was re-presented",
		DetailHash:  hex.EncodeToString(sum[:]),
		OccurredAt:  m.clock.Now().Time(),
	}
	if err := m.host.Publish(ctx, event.FromObservation(tenant.String(), Name, finding)); err != nil {
		m.debugf("governance: emit approval replay finding failed", "err", err)
	}
}

// canCancel admits the requesting session, the human requester (stable user id),
// or a principal the admission seam admits at approval admin. A session never
// inherits the human admin bypass.
func canCancel(mc api.ModuleContext, rec model.Record, tenantAdmin bool) bool {
	if sid := mc.Principal.SessionIdentity; sid != "" {
		// A session acts only as its own requester, regardless of its launcher's
		// administrator role. The human cancellation rules remain below.
		return mc.Principal.SessionScope() == mc.Tenant && rec.String(colApprovalSessionRef) == sid && rec.String(colRequestedBy) == "session:"+sid
	}
	if u := mc.Principal.UserID.String(); u != "" && u == rec.String(colRequestedByUser) {
		return true
	}
	return tenantAdmin
}

// UseGrantReuseWindow tells the approval reads how long after its decision the ship
// gate reuses an approved grant, per tenant (the composition root binds the approval
// bridge's window).
func (m *Module) UseGrantReuseWindow(f func(model.TenantID) time.Duration) {
	m.grantReuseWindow = f
}

// UseApprovalCapacity bounds session quorums by the people who may decide an approval
// (PermissionApprove). Other critical actions keep their floor (twoPersonActions,
// UseOtherApprovers).
func (m *Module) UseApprovalCapacity(f func(context.Context, model.TenantID) (int64, error)) {
	m.approvalCapacity = f
}

// SoleAdministrator reports whether p is the only person who administers tenant and nobody
// else there may decide an approval, so nobody else could approve what they ask for. Somebody
// who is not an administrator and holds governance:approval:admin, by a custom role or a
// policy, is an approver: with one, the answer is no. It is false in every doubt: where
// administrators are not counted or approvers cannot be listed, when a policy fails for one of
// them, and for a session, an agent or a token no person stands behind.
func (m *Module) SoleAdministrator(ctx context.Context, tenant model.TenantID, p auth.Principal) (bool, error) {
	if m.approvalCapacity == nil || m.approvalAuthenticator == nil || m.approvalAuthorizer == nil ||
		p.IsPurposeRestricted() || p.IsSessionCredential() ||
		!auth.PersonRefOf(p).Stable() || !p.OrganizationAdminIn(tenant) {
		return false, nil
	}
	if n, err := m.approvalCapacity(ctx, tenant); err != nil || n > 1 {
		return false, err
	}
	return m.approvers().NobodyBesides(ctx, tenant, p.UserID)
}

func (m *Module) sessionApprovalQuorum(ctx context.Context, tenant model.TenantID, n int64, group string) (int64, error) {
	if m.approvalCapacity == nil {
		return n, nil
	}
	count := m.approvalCapacity
	if approvers, asked := m.askedApprovers(group); asked {
		count = approvers.Count
	}
	// Who may approve is the organization's answer, also for a person placed in a department.
	capacity, err := count(api.EngineAuthority(ctx), tenant)
	if err != nil {
		return 0, err
	}
	if capacity < 1 {
		capacity = 1
	}
	if n > capacity {
		n = capacity
	}
	return n, nil
}

// approvalBound is how many approvals the people of an organization can give a request for
// action that requesterUser opens: what boundedByPeople caps its threshold at. The person who
// asks never approves, so an action two people carry out counts the others who may approve, and
// waits for one approval at least. Every other action has no bound. group is the group the
// request was escalated to, "" for none: its people approve too, so they are counted.
func (m *Module) approvalBound(ctx context.Context, tenant model.TenantID, action, requesterUser, group string) (int64, error) {
	if action == "sessions.run.launch" {
		return m.sessionApprovalQuorum(ctx, tenant, maxApprovalCount, group)
	}
	if _, ok := twoPersonActions[action]; !ok || m.otherApprovers == nil || requesterUser == "" {
		return maxApprovalCount, nil
	}
	besides := m.otherApprovers
	if approvers, asked := m.askedApprovers(group); asked {
		besides = approvers.Besides
	}
	others, err := besides(api.EngineAuthority(ctx), tenant, model.ID(requesterUser))
	if err != nil {
		return 0, err
	}
	return max(1, others), nil
}

// decisionBound is approvalBound for a stored request: the people there are now, so a request
// opened when more people could approve can still be decided by those who stay.
// The count reads the accounts, so it comes before the decision's transaction; what the request
// asks and who asked never change. A request that is not there is answered by that transaction.
func (m *Module) decisionBound(ctx context.Context, data approvalData, tenant model.TenantID, id model.ID) (int64, error) {
	var action, requesterUser, group string
	err := data.View(ctx, func(sc store.Scope) error {
		repo, err := sc.Ext(approvalKind)
		if err != nil {
			return err
		}
		rec, err := repo.Get(ctx, id)
		if err != nil {
			return err
		}
		action, requesterUser, group = rec.String(colAction), rec.String(colRequestedByUser), rec.String(colEscalatedGroup)
		return nil
	})
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return 0, err
	}
	return m.approvalBound(ctx, tenant, action, requesterUser, group)
}

// RecordedLauncher is who an approval request records in launched_by: who launched the session it
// comes from, on a session's request or on a change a policy classified, and on any other request
// person, whom the engine verified behind it (RequestPerson), never one it states. The launcher
// never blocks an approval: anything but a person's actor is dropped.
func RecordedLauncher(sessionRef, changeClass, launchedBy, person string) string {
	if sessionRef == "" && changeClass == "" {
		return person
	}
	if len(launchedBy) > maxMatchLen || (!strings.HasPrefix(launchedBy, "user:") && !strings.HasPrefix(launchedBy, "token:")) {
		return ""
	}
	return launchedBy
}

func normalizeApprovalRequest(in *createApprovalRequest) error {
	in.SubjectKind = strings.TrimSpace(in.SubjectKind)
	in.SubjectRef = strings.TrimSpace(in.SubjectRef)
	in.Action = strings.TrimSpace(in.Action)
	if in.Action == "" {
		return errors.New("action is required")
	}
	// action and subject_kind ride the immutable audit Meta (below), so they must be
	// bounded short identifiers and carry no credential — the same minimal-data
	// guard policy specs get (docs/SECURITY-HARDENING.md); subject_ref is bounded and scanned too.
	if len(in.Action) > maxMatchLen || len(in.SubjectKind) > maxMatchLen {
		return errors.New("action and subject_kind must be short identifiers")
	}
	if len(in.SessionRef) > maxMatchLen || containsInlineCredential(in.SessionRef) {
		return errors.New("invalid session_ref")
	}
	in.LaunchedBy = RecordedLauncher(in.SessionRef, in.ChangeClass, in.LaunchedBy, "") // openApprovalRecord adds the person
	if len(in.SubjectRef) > maxNoteLen {
		return errors.New("subject_ref too long")
	}
	if containsInlineCredential(in.Action) || containsInlineCredential(in.SubjectKind) || containsInlineCredential(in.SubjectRef) {
		return errors.New("action and subject fields must not contain a credential")
	}
	if len(in.Reason) > maxApprovalReasonLen {
		return errors.New("reason too long")
	}
	reason, err := redact.CleanMasked(in.Reason, in.ReasonMasks)
	if err != nil {
		return err
	}
	in.Reason = reason
	in.Review, err = normalizeApprovalReview(in.Review, in.ReviewMasks)
	if err != nil {
		return err
	}
	if in.RequiredApprovals < 0 || in.RequiredApprovals > maxApprovalCount ||
		in.ExpiresInSeconds < 0 || in.ExpiresInSeconds > maxSeconds ||
		in.EscalateInSeconds < 0 || in.EscalateInSeconds > maxSeconds {
		return errors.New("approval window or count out of range")
	}
	if in.ChangeClass == "" {
		in.ChangePaths = nil
	} else if !validChangeClass(in.ChangeClass) || len(in.ChangePaths) > maxChangePaths {
		return errors.New("invalid change class or too many change paths")
	}
	for _, p := range in.ChangePaths {
		if p == "" || len(p) > maxNoteLen {
			return errors.New("invalid change path")
		}
	}
	return nil
}

// policyPerson is the person whose policies govern a request: the person who asked, or for a
// request a session or the engine proposed, the person launched_by names. A classified change
// outside a session is the exception: there launched_by says whose change it is, not who asks.
// When no person asked for one, an automation did, and every policy of the organization governs
// it. Separation of duty keeps reading requested_by_user.
func policyPerson(requestedByUser, sessionRef, changeClass, launchedBy string) string {
	if requestedByUser != "" || (sessionRef == "" && changeClass != "") {
		return requestedByUser
	}
	return auth.PersonRefFromActor(launchedBy).User
}

// approvalPolicySubject is policyPerson of a stored request.
func approvalPolicySubject(rec model.Record) string {
	return policyPerson(rec.String(colRequestedByUser), rec.String(colApprovalSessionRef), rec.String(colChangeClass), rec.String(colLaunchedBy))
}

// sessionLauncher is the audit actor of the person a session principal acts for: the session
// credential keeps its launcher's user, and the person that a delegated token acts for. A
// session with no person behind it names no one.
func sessionLauncher(p auth.Principal) string {
	person := p.Person()
	if person.IsZero() {
		return ""
	}
	return "user:" + person.String()
}

func (m *Module) approvalPolicies(ctx context.Context, sc store.Scope, userID string) ([]model.Policy, error) {
	if m.policyResolver != nil {
		policies, selected, err := m.policyResolver.ApprovalPolicies(ctx, sc, userID)
		if err != nil || selected {
			return policies, err
		}
	}
	return loadApprovalPolicies(ctx, sc)
}

// approvalPolicyLookup shares the tenant snapshot when no person resolver is wired.
func (m *Module) approvalPolicyLookup(ctx context.Context, sc store.Scope, fallback []model.Policy) func(model.Record) ([]model.Policy, error) {
	return func(rec model.Record) ([]model.Policy, error) {
		if m.policyResolver == nil {
			return fallback, nil
		}
		return m.approvalPolicies(ctx, sc, approvalPolicySubject(rec))
	}
}
