// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/olivaresai/olivares/connectors/redact"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

const (
	codeWorkspaceDriftBlocked = "workspace_drift_blocked"

	workspaceDriftOutcomeVerified = "verified_unchanged"
	workspaceDriftOutcomeBlocked  = "blocked_drifted"

	workspaceDriftCoverageNone = "none"

	workspaceDriftAuditTimeout = 5 * time.Second
)

var (
	errWorkspaceDriftCheck            = errors.New("workspace drift check required")
	errWorkspaceDriftGuardUnavailable = errors.New("workspace drift guard unavailable")
)

// WorkspaceDriftReceipt carries minimal-data, tamper-evident audit receipt
// metadata emitted on both clean pre-execution verification passes and
// fail-closed blocks. It never carries file contents, HMAC salts, or raw host paths.
type WorkspaceDriftReceipt struct {
	Drifted         bool
	Outcome         string
	BaselineDigest  string
	CurrentDigest   string
	SnapshotVersion int
	Coverage        string
	ErrorClass      string
	Notice          string
	Meta            map[string]any

	// Internal verification binding used to ensure the consume transaction
	// commits against the exact approval and baseline snapshot that passed.
	approvalID  string
	baselineRaw string
}

// WorkspaceDriftGuard captures a baseline workspace tree snapshot when a
// workspace-scoped approval opens and verifies before execution (consume) that
// the workspace tree has not drifted. Implementations live outside governance
// (wired by the composition root using modules/sessions) to avoid circular
// imports.
type WorkspaceDriftGuard interface {
	// CaptureBaseline resolves the workspace directory for req (if applicable)
	// and captures a serialized baseline snapshot. Returning (nil, false, nil, nil)
	// indicates this approval is not bound to a local workspace directory. Any
	// non-nil error MUST fail closed and prevent the approval from opening; the
	// optional receipt carries structured audit metadata including error_class.
	CaptureBaseline(ctx context.Context, tenant model.TenantID, req ApprovalRequest) (snapshotJSON []byte, bound bool, receipt *WorkspaceDriftReceipt, err error)

	// VerifyBeforeConsume re-captures the current workspace snapshot for
	// workspaceDir against baselineJSON and verifies 100% unchanged tree state.
	// It MUST fail closed if workspaceDir is empty or does not match the
	// baseline's bound directory. It ALWAYS returns a WorkspaceDriftReceipt
	// suitable for the audit ledger—both on clean pass and on fail-closed block.
	// Returning a non-nil error blocks consumption.
	VerifyBeforeConsume(ctx context.Context, tenant model.TenantID, approvalID, workspaceDir string, baselineJSON []byte) (WorkspaceDriftReceipt, error)

	// VerifyBeforeReuse is the check of a decision given for the rest of a session, in a folder
	// the agent keeps editing: whether what decides the programs Git runs there (configuration
	// and hooks) is still what the baseline recorded. Any error asks a person again.
	VerifyBeforeReuse(ctx context.Context, tenant model.TenantID, workspaceDir string, baselineJSON []byte) error
}

// WithWorkspaceDriftGuard configures the workspace tree-drift guard at module
// construction time.
func WithWorkspaceDriftGuard(g WorkspaceDriftGuard) Option {
	return func(m *Module) {
		m.workspaceDrift = g
	}
}

// UseWorkspaceDriftGuard wires the workspace tree-drift guard after module
// construction (e.g. during composition root boot).
func (m *Module) UseWorkspaceDriftGuard(g WorkspaceDriftGuard) {
	m.workspaceDrift = g
}

// HasWorkspaceDriftGuard reports whether a workspace tree-drift guard is wired.
func (m *Module) HasWorkspaceDriftGuard() bool {
	return m != nil && m.workspaceDrift != nil
}

type workspaceDriftCheck struct {
	approvalID   string
	workspaceDir string
	baselineJSON []byte
}

func extractBaselineWorkspaceDir(baselineRaw string) string {
	if baselineRaw == "" {
		return ""
	}
	var env struct {
		WorkspaceDir string `json:"workspace_dir"`
	}
	if err := json.Unmarshal([]byte(baselineRaw), &env); err != nil {
		return ""
	}
	return strings.TrimSpace(env.WorkspaceDir)
}

var workspaceDriftAuditMetaAllowlist = map[string]struct{}{
	"snapshot_version": {},
	"coverage":         {},
	"baseline_digest":  {},
	"current_digest":   {},
	"baseline_head":    {},
	"current_head":     {},
	"outcome":          {},
	"error_class":      {},
	"approval_id":      {},
}

func (r *WorkspaceDriftReceipt) matches(approvalID, baselineRaw string) bool {
	return r != nil && !r.Drifted && r.Outcome == workspaceDriftOutcomeVerified &&
		r.approvalID == approvalID && r.baselineRaw == baselineRaw
}

func (r WorkspaceDriftReceipt) auditMeta(approvalID, fallbackErrClass string) map[string]any {
	meta := make(map[string]any, len(workspaceDriftAuditMetaAllowlist)+3)
	for k, v := range r.Meta {
		if _, allowed := workspaceDriftAuditMetaAllowlist[k]; allowed {
			meta[k] = v
		}
	}
	if approvalID != "" {
		meta["approval_id"] = approvalID
	}
	if _, ok := meta["drifted"]; !ok {
		meta["drifted"] = r.Drifted
	}
	outcome := r.Outcome
	if outcome == "" {
		if r.Drifted {
			outcome = workspaceDriftOutcomeBlocked
		} else {
			outcome = workspaceDriftOutcomeVerified
		}
	}
	meta["drift_outcome"] = outcome
	if r.SnapshotVersion > 0 {
		meta["snapshot_version"] = r.SnapshotVersion
	}
	coverage := r.Coverage
	if coverage == "" {
		if existing, ok := meta["coverage"].(string); ok && existing != "" {
			coverage = existing
		} else {
			coverage = workspaceDriftCoverageNone
		}
	}
	meta["coverage"] = coverage
	if r.BaselineDigest != "" {
		meta["baseline_digest"] = r.BaselineDigest
	}
	if r.CurrentDigest != "" {
		meta["current_digest"] = r.CurrentDigest
	}
	errClass := r.ErrorClass
	if errClass == "" {
		if existing, ok := meta["error_class"].(string); ok && existing != "" {
			errClass = existing
		} else if fallbackErrClass != "" {
			errClass = fallbackErrClass
		}
	}
	if errClass != "" {
		meta["error_class"] = errClass
	}
	return meta
}

func classifyGovernanceDriftError(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	if errors.Is(err, context.Canceled) {
		return "canceled"
	}
	return "snapshot_invalid"
}

// captureWorkspaceBaseline captures a baseline workspace snapshot before an
// approval record is created. Any snapshot failure fails closed: an immutable
// audit receipt is appended and the approval is refused.
func (m *Module) captureWorkspaceBaseline(ctx context.Context, data approvalData, mc api.ModuleContext, actor, actorKind string, in *createApprovalRequest) error {
	if m.workspaceDrift == nil {
		return nil
	}
	snapJSON, bound, receipt, err := m.workspaceDrift.CaptureBaseline(ctx, mc.Tenant, *in)
	if err != nil {
		var rec WorkspaceDriftReceipt
		if receipt != nil {
			rec = *receipt
		}
		rec.Drifted = true
		rec.Outcome = workspaceDriftOutcomeBlocked
		if rec.Coverage == "" {
			rec.Coverage = workspaceDriftCoverageNone
		}
		errClass := rec.ErrorClass
		if errClass == "" {
			errClass = classifyGovernanceDriftError(err)
		}
		meta := rec.auditMeta("", errClass)
		meta["phase"] = "open"
		meta["action"] = in.Action
		meta["subject_kind"] = in.SubjectKind
		m.recordWorkspaceDriftOpenBlocked(ctx, data, actor, actorKind, meta)
		return approvalDecisionError{
			Status:  http.StatusConflict,
			Code:    codeWorkspaceDriftBlocked,
			Message: workspaceDriftRefusalMessage(rec, err),
			Cause:   err,
		}
	}
	if !bound {
		return nil
	}
	if len(snapJSON) == 0 {
		emptyErr := errors.New("workspace baseline snapshot is empty")
		rec := WorkspaceDriftReceipt{
			Drifted:    true,
			Outcome:    workspaceDriftOutcomeBlocked,
			Coverage:   workspaceDriftCoverageNone,
			ErrorClass: "snapshot_invalid",
		}
		meta := rec.auditMeta("", "snapshot_invalid")
		meta["phase"] = "open"
		meta["action"] = in.Action
		meta["subject_kind"] = in.SubjectKind
		m.recordWorkspaceDriftOpenBlocked(ctx, data, actor, actorKind, meta)
		return approvalDecisionError{
			Status:  http.StatusConflict,
			Code:    codeWorkspaceDriftBlocked,
			Message: "Workspace baseline snapshot could not be captured; approval cannot open.",
			Cause:   emptyErr,
		}
	}
	in.WorkspaceSnapshot = string(snapJSON)
	if receipt != nil {
		baseMeta := map[string]any{
			"coverage": receipt.Coverage,
		}
		if receipt.SnapshotVersion > 0 {
			baseMeta["snapshot_version"] = receipt.SnapshotVersion
		}
		if receipt.BaselineDigest != "" {
			baseMeta["baseline_digest"] = receipt.BaselineDigest
		}
		in.WorkspaceBaselineMeta = baseMeta
	}
	return nil
}

func (m *Module) recordWorkspaceDriftOpenBlocked(ctx context.Context, data approvalData, actor, actorKind string, meta map[string]any) {
	if data == nil {
		return
	}
	auditCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), workspaceDriftAuditTimeout)
	defer cancel()
	_ = data.Mutate(auditCtx, func(sc store.Scope) error {
		_, err := sc.Audit().Append(auditCtx, model.AuditDraft{
			Actor:      actor,
			ActorKind:  actorKind,
			Action:     "governance.approval.workspace_drift_blocked",
			TargetKind: approvalKind,
			Meta:       meta,
		})
		return err
	})
}

func (m *Module) recordWorkspaceDriftConsumeBlocked(
	ctx context.Context,
	data approvalData,
	mc api.ModuleContext,
	id model.ID,
	receipt WorkspaceDriftReceipt,
	in consumeApprovalRequest,
	errClass string,
) {
	if data == nil {
		return
	}
	meta := receipt.auditMeta(id.String(), errClass)
	meta["phase"] = "consume"
	meta["consumer_id"] = in.ConsumerID
	if in.PolicyVersion != "" {
		meta["policy_version"] = in.PolicyVersion
	}
	auditCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), workspaceDriftAuditTimeout)
	defer cancel()
	_ = data.Mutate(auditCtx, func(sc store.Scope) error {
		return auditEvent(auditCtx, sc, mc, "governance.approval.workspace_drift_blocked", approvalKind, id, meta)
	})
}

// WorkspaceChanged is the sentence of an approval refused because the session's folder is not the one it
// was asked in, naming what changed; false for any other error.
func WorkspaceChanged(err error) (string, bool) {
	var refusal approvalDecisionError
	if errors.As(err, &refusal) && refusal.Code == codeWorkspaceDriftBlocked {
		return refusal.Message, true
	}
	return "", false
}

func workspaceDriftRefusalMessage(receipt WorkspaceDriftReceipt, err error) string {
	if notice := strings.TrimSpace(redact.Clean(receipt.Notice)); notice != "" {
		return notice
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "Workspace drift verification timed out; approval cannot be executed."
	}
	if receipt.Drifted {
		return "Workspace changed or could not be verified unchanged since approval opened."
	}
	return "Workspace drift verification failed; approval cannot proceed."
}
