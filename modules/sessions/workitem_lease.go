// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

const (
	workLeaseVacant   = "vacant"
	workLeaseActive   = "active"
	workLeaseReleased = "released"
	workLeaseExpired  = "expired"
	workLeaseRevoked  = "revoked"
)

func workLeaseFenceState(rec model.Record) (fenceState, error) {
	s := fenceState{Holder: workLeaseHolderKey(rec.String(colLeaseHolderSID), rec.String(colLeaseHolderRunRef), rec.String(colLeaseHolderAgentRef)), Fence: rec.Int(colLeaseFence), RenewalCount: rec.Int(colLeaseRenewalCount), EndReason: rec.String(colLeaseEndReason)}
	switch rec.String(colLeaseState) {
	case workLeaseVacant:
		s.Lifecycle = fenceVacant
	case workLeaseActive:
		s.Lifecycle = fenceActive
	case workLeaseReleased:
		s.Lifecycle = fenceReleased
	case workLeaseExpired:
		s.Lifecycle = fenceExpired
	case workLeaseRevoked:
		s.Lifecycle = fenceRevoked
	default:
		return fenceState{}, unknown("evidence_unavailable", nil)
	}
	var err error
	if s.AcquiredAt, err = optionalLeaseTime(rec, colLeaseAcquiredAt); err != nil {
		return fenceState{}, err
	}
	if s.RenewedAt, err = optionalLeaseTime(rec, colLeaseRenewedAt); err != nil {
		return fenceState{}, err
	}
	if s.ExpiresAt, err = optionalLeaseTime(rec, colLeaseExpiresAt); err != nil {
		return fenceState{}, err
	}
	if s.EndedAt, err = optionalLeaseTime(rec, colLeaseEndedAt); err != nil {
		return fenceState{}, err
	}
	return s, nil
}

func findWorkLease(ctx context.Context, sc store.Scope, itemID model.ID) (model.Record, bool, error) {
	repo, err := sc.Ext(workLeaseKind)
	if err != nil {
		return nil, false, err
	}
	rows, err := listAll(ctx, repo, model.Filter{Column: colWorkItemID, Op: model.OpEq, Value: itemID.String()})
	if err != nil || len(rows) == 0 {
		return nil, false, err
	}
	if len(rows) != 1 {
		return nil, false, broken(http.StatusConflict, "state_conflict")
	}
	return rows[0], true, nil
}

func transactionNow(ctx context.Context, sc store.Scope) (model.Timestamp, error) {
	clock, ok := sc.(store.TransactionClock)
	if !ok {
		return model.Timestamp{}, unknown("clock_unavailable", nil)
	}
	now, err := clock.TransactionNow(ctx)
	if err != nil {
		return model.Timestamp{}, unknown("clock_unavailable", err)
	}
	return now, nil
}

func observeLeaseClock(ctx context.Context, sc store.Scope, workspace model.ID) (model.Timestamp, error) {
	now, err := transactionNow(ctx, sc)
	if err != nil {
		return model.Timestamp{}, err
	}
	guard, found, err := leaseClockGuard(ctx, sc, workspace)
	if err != nil {
		return model.Timestamp{}, err
	}
	if !found || guard.IsNull(colGuardLastDBTime) {
		return now, nil
	}
	last, err := model.ParseTimestamp(guard.String(colGuardLastDBTime))
	if err != nil {
		return model.Timestamp{}, unknown("evidence_unavailable", err)
	}
	if now.Before(last) {
		return model.Timestamp{}, unknown("clock_rollback", nil)
	}
	return now, nil
}

func lockWorkLeaseItem(ctx context.Context, sc store.Scope, tenant model.TenantID, workspace, itemID model.ID) error {
	return lockLeaseTransaction(ctx, sc, "sessions.work_lease:"+tenant.String()+":"+workspace.String()+":"+itemID.String())
}

func mapWorkFenceError(err error) error { //nolint:unused // used by modules/sessions/runtime_work_launch.go (//go:build enterprise)
	if errors.Is(err, errFenceHeld) {
		return broken(http.StatusConflict, "lease_held")
	}
	if errors.Is(err, errFenceLost) {
		return broken(http.StatusConflict, "stale_fence")
	}
	if errors.Is(err, ErrFenceExhausted) {
		return &workError{status: http.StatusConflict, code: "fence_exhausted", verdict: VerdictBroken, cause: ErrFenceExhausted}
	}
	return err
}

func workLeaseFromRecord(rec model.Record, now time.Time, verdict AssessmentVerdict, code string) (WorkLease, error) {
	state, err := workLeaseFenceState(rec)
	if err != nil {
		return WorkLease{}, err
	}
	lease := WorkLease{ID: recordID(rec), WorkspaceID: model.ID(rec.String(colWorkWorkspaceID)), WorkItemID: model.ID(rec.String(colWorkItemID)), Version: rec.Int(model.ColVersion), HolderSID: rec.String(colLeaseHolderSID), HolderRunRef: rec.String(colLeaseHolderRunRef), HolderAgentRef: rec.String(colLeaseHolderAgentRef), Fence: rec.Int(colLeaseFence), State: rec.String(colLeaseState), AcquiredAt: rec.String(colLeaseAcquiredAt), RenewedAt: rec.String(colLeaseRenewedAt), ExpiresAt: rec.String(colLeaseExpiresAt), EndedAt: rec.String(colLeaseEndedAt), EndReason: rec.String(colLeaseEndReason), RenewalCount: rec.Int(colLeaseRenewalCount), LivenessVerdict: verdict, LivenessCode: code}
	if verdict == VerdictClean {
		lease.Live = fenceIsLive(state, now)
	}
	return lease, nil
}

func validCanonicalSID(sid string) bool {
	_, err := canonicalSIDID(sid)
	return err == nil
}

func workLeaseHolderKey(sid, runRef, agentRef string) string {
	return sid + "\x00" + runRef + "\x00" + agentRef
}

func optionalLeaseTime(rec model.Record, column string) (time.Time, error) {
	if rec.IsNull(column) {
		return time.Time{}, nil
	}
	ts, err := model.ParseTimestamp(rec.String(column))
	if err != nil {
		return time.Time{}, unknown("evidence_unavailable", err)
	}
	return ts.Time(), nil
}

func leaseClockGuard(ctx context.Context, sc store.Scope, workspace model.ID) (model.Record, bool, error) {
	repo, err := sc.Ext(workGuardKind)
	if err != nil {
		return nil, false, err
	}
	rows, err := listAll(ctx, repo,
		model.Filter{Column: colWorkWorkspaceID, Op: model.OpEq, Value: workspace.String()},
		model.Filter{Column: colGuardKind, Op: model.OpEq, Value: "lease_clock"})
	if err != nil || len(rows) == 0 {
		return nil, false, err
	}
	if len(rows) != 1 {
		return nil, false, broken(http.StatusConflict, "state_conflict")
	}
	return rows[0], true, nil
}

func lockLeaseTransaction(ctx context.Context, sc store.Scope, key string) error {
	locker, ok := sc.(store.TransactionLocker)
	if !ok {
		return unknown("coordination_unavailable", nil)
	}
	if err := locker.LockTransaction(ctx, key); err != nil {
		return unknown("coordination_unavailable", err)
	}
	return nil
}

func canonicalSIDID(sid string) (model.ID, error) {
	if !strings.HasPrefix(sid, sidPrefix) || len(sid) != len(sidPrefix)+36 {
		return "", fmt.Errorf("sessions: invalid canonical sid")
	}
	id, err := model.ParseID(strings.TrimPrefix(sid, sidPrefix))
	if err != nil || sid != sidPrefix+id.String() {
		return "", fmt.Errorf("sessions: invalid canonical sid")
	}
	return id, nil
}
