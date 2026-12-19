// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/governance"
	"github.com/olivaresai/olivares/modules/sessions"
)

const workspaceDriftGuardTimeout = 15 * time.Second

// workspaceDriftGuardAdapter is the production composition-root adapter
// implementing governance.WorkspaceDriftGuard using modules/sessions workspace
// tree-drift snapshotting and fail-closed verification.
type workspaceDriftGuardAdapter struct {
	timeout time.Duration
}

func newWorkspaceDriftGuard() governance.WorkspaceDriftGuard {
	return &workspaceDriftGuardAdapter{timeout: workspaceDriftGuardTimeout}
}

func (g *workspaceDriftGuardAdapter) callTimeout() time.Duration {
	if g != nil && g.timeout > 0 {
		return g.timeout
	}
	return workspaceDriftGuardTimeout
}

func (g *workspaceDriftGuardAdapter) CaptureBaseline(
	ctx context.Context,
	_ model.TenantID,
	req governance.ApprovalRequest,
) ([]byte, bool, *governance.WorkspaceDriftReceipt, error) {
	dir := strings.TrimSpace(req.WorkspaceDir)
	if dir == "" {
		return nil, false, nil, nil
	}
	callCtx, cancel := context.WithTimeout(ctx, g.callTimeout())
	defer cancel()

	snap, err := sessions.SnapshotWorkspaceTree(callCtx, dir)
	if err != nil {
		rec := governance.WorkspaceDriftReceipt{
			Drifted:         true,
			Outcome:         sessions.DriftOutcomeBlockedDrifted,
			SnapshotVersion: 2,
			Coverage:        sessions.DriftCoverageNone,
			ErrorClass:      sessions.ClassifyWorkspaceDriftError(err),
		}
		return nil, true, &rec, err
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		rec := governance.WorkspaceDriftReceipt{
			Drifted:         true,
			Outcome:         sessions.DriftOutcomeBlockedDrifted,
			SnapshotVersion: snap.Version,
			Coverage:        sessions.DriftCoverageNone,
			ErrorClass:      sessions.DriftErrorClassSnapshotInvalid,
		}
		return nil, true, &rec, errors.Join(sessions.ErrWorkspaceSnapshotInvalid, err)
	}
	rec := governance.WorkspaceDriftReceipt{
		Drifted:         false,
		Outcome:         sessions.DriftOutcomeVerifiedUnchanged,
		BaselineDigest:  snap.Digest,
		SnapshotVersion: snap.Version,
		Coverage:        snap.Coverage,
	}
	return raw, true, &rec, nil
}

func (g *workspaceDriftGuardAdapter) VerifyBeforeConsume(
	ctx context.Context,
	_ model.TenantID,
	approvalID, workspaceDir string,
	baselineJSON []byte,
) (governance.WorkspaceDriftReceipt, error) {
	callCtx, cancel := context.WithTimeout(ctx, g.callTimeout())
	defer cancel()

	dir := strings.TrimSpace(workspaceDir)
	if dir == "" {
		return governance.WorkspaceDriftReceipt{
			Drifted:         true, //verifier-truth:allow fail-closed drift refusal when workspace dir is missing
			Outcome:         sessions.DriftOutcomeBlockedDrifted,
			SnapshotVersion: 2,
			Coverage:        sessions.DriftCoverageNone,
			ErrorClass:      sessions.DriftErrorClassSnapshotInvalid,
		}, sessions.ErrWorkspaceSnapshotInvalid
	}

	drift, err := sessions.VerifyWorkspaceDriftBeforeConsume(callCtx, approvalID, dir, baselineJSON)
	return toGovernanceWorkspaceDriftReceipt(drift, err), err
}

func toGovernanceWorkspaceDriftReceipt(d sessions.WorkspaceTreeDrift, err error) governance.WorkspaceDriftReceipt {
	errClass := d.ErrorClass
	if errClass == "" && err != nil {
		errClass = sessions.ClassifyWorkspaceDriftError(err)
	}
	drifted := d.Drifted || err != nil
	outcome := d.Outcome()
	if drifted {
		outcome = sessions.DriftOutcomeBlockedDrifted
	}
	return governance.WorkspaceDriftReceipt{
		Drifted:         drifted,
		Outcome:         outcome,
		BaselineDigest:  d.BaselineDigest,
		CurrentDigest:   d.CurrentDigest,
		SnapshotVersion: d.SnapshotVersion,
		Coverage:        d.Coverage,
		ErrorClass:      errClass,
		Notice:          sessions.FormatDriftNotice(d),
		Meta:            d.AuditMeta(),
	}
}
