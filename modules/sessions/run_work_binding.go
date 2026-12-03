// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A run's work binding as every build reads it. A run a work item launched carries its durable
// launch stamp (run_work_lease.go): the shared runtime refuses it an unfenced control while its
// work lease is live, and records what a fenced action settled or left ambiguous. Driving a run
// through its work lease is Olivares AI Engineer (EDITIONS K2, runtime_work.go); a build without
// it refuses those entry points (edition_work_runtime_noenterprise.go).

const (
	workInputAccepted = "work_input_accepted"
	// workInterruptAccepted is a SEPARATE settlement name from the input one, not a
	// reuse. Both leave the run active and settle under the same postcondition, so
	// sharing a name would have compiled and worked; it would also have made the
	// durable ledger unable to answer "was this generation spoken to, or canceled?"
	// — and the ledger is the only place that question can be asked afterwards.
	workInterruptAccepted  = "work_interrupt_accepted"
	workInputAmbiguous     = "work_input_ambiguous"
	workInterruptAmbiguous = "work_interrupt_ambiguous"
	workStopConfirmed      = "work_stop_confirmed"
	workStopAmbiguous      = "work_stop_ambiguous"
)

// runHasWorkBinding is deliberately conservative: any non-NULL member of the
// durable launch stamp makes the run work-bound. A partially written/corrupt stamp
// must never fall through to an unfenced legacy control path.
func runHasWorkBinding(rec model.Record) bool {
	return !rec.IsNull(colRunWorkItemID) ||
		!rec.IsNull(colRunWorkLeaseFence) ||
		!rec.IsNull(colRunWorkDispatchKey) ||
		!rec.IsNull(colRunWorkOwnerEpoch) ||
		!rec.IsNull(colRunWorkLaunchSpecHash)
}

// Resume retains its launch commitment: ending a work lease does not authorize
// an ordinary relaunch of a work-bound run. Live input/Stop instead ask the
// current lease through refuseUnfencedActiveWork below.
func (m *Module) refuseLegacyControlUnderWork(
	_ context.Context,
	_ model.TenantID,
	rec model.Record,
) error {
	if runHasWorkBinding(rec) {
		return conflictErr("work-bound session requires fenced runtime control")
	}
	return nil
}

// refuseUnfencedActiveWork admits ordinary control after work ends, retaining
// the stamp as history. A partial stamp or unavailable lease never grants that
// control. Re-read the generation under the existing item lock: a re-acquire
// between loadRun and this admission closes the unfenced path again.
//
// As with assertRunWorkLease, authority linearizes in this committed mutation;
// no database lock spans child I/O. The caller holds the run operation lock and
// the shared effect path separately re-proves the owned launch and Claim.
// An explicit fence always uses the fenced path, including after the lease ends.
func (m *Module) refuseUnfencedActiveWork(ctx context.Context, tenant model.TenantID, rec model.Record) error {
	if !runHasWorkBinding(rec) {
		return nil
	}
	fence := rec.Int(colRunWorkLeaseFence)
	if _, err := parseRunWorkStamp(rec, fence, false); err != nil {
		return conflictErr("session work binding is incomplete or invalid")
	}
	err := m.workData(tenant).Mutate(ctx, func(sc store.Scope) error {
		e, err := loadLockedRunWork(ctx, sc, tenant, rec.String(colRunRef), fence, false)
		if err != nil {
			return err
		}
		state, err := workLeaseFenceState(e.lease)
		if err != nil {
			return err
		}
		if state.Fence < e.stamp.fence {
			return unknown("evidence_unavailable", nil)
		}
		if state.Lifecycle == fenceActive && fenceIsLive(state, e.now.Time()) {
			return conflictErr("active work lease requires fenced runtime control")
		}
		return nil
	})
	if we := asWorkError(err); we != nil && (we.code == "stale_fence" || we.code == "dispatch_conflict") {
		return conflictErr("session work lease changed; use its current fence")
	}
	return err
}

// maxWorkTextInputBytes bounds the text of one work-fenced turn at 128 KiB, measured
// on the text as submitted. It is a different subject from the HTTP intake limit,
// which bounds the whole request document at 1 MiB in decodeJSONBody
// (runtime_dto.go), and it applies to this fenced route and its in-process callers
// rather than to provider input in general.
const maxWorkTextInputBytes = 128 * 1024

// recordAmbiguousWorkAction persists the uncertainty without payload content.
// The original observation error is retained for errors.Is/errors.As; a failure
// to write the ambiguity is joined and logged, never collapsed into success.
func (m *Module) recordAmbiguousWorkAction(
	ctx context.Context,
	tenant model.TenantID,
	runRef string,
	generation runtimeWorkGeneration,
	event string,
	cause error,
) error {
	if err := m.settleRunWorkAction(ctx, tenant, runRef, generation, event); err != nil {
		if ctx.Value(interruptOperationKey{}) == nil {
			m.warnf("sessions: could not persist ambiguous work runtime outcome",
				"run_ref", runRef, "event", event, "err", redactErr(err))
		}
		cause = errors.Join(cause, err)
	}
	return unknown(event, cause)
}
