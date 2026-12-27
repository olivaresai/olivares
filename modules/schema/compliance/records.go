// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package compliance

import (
	"context"
	"errors"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Records is what every edition does with the records modules/compliance stores: it reads
// the stored legal holds (CheckHold), applies again after a restore every erasure the
// restored store predates (ReplayErasures), runs the physical erasure over the erasure
// target registry, and counts the stored purge schedules a Community engine does not
// apply. modules/compliance builds one over its own data handle and seams; a build that
// withholds the module builds one at its composition root, and the engine boot hands it
// the data handle every module is given (UseData).
type Records struct {
	data        api.ModuleData
	clock       model.Clock
	accounts    AccountEraser
	tombstones  TombstoneLog
	erasedSpace store.ErasedSpaceReclaimer
}

// NewRecords returns the records over data (nil until UseData binds it), with clock
// (the system clock when nil), the account eraser of a replayed erasure (the honest
// not-wired default when nil) and the tombstone log (none kept when nil).
func NewRecords(data api.ModuleData, clock model.Clock, accounts AccountEraser, tombstones TombstoneLog) *Records {
	if clock == nil {
		clock = model.SystemClock{}
	}
	if accounts == nil {
		accounts = NotWiredAccountEraser{}
	}
	return &Records{data: data, clock: clock, accounts: accounts, tombstones: tombstones}
}

// UseData receives the tenant-parameterized data handle (the api.DataConsumer seam).
func (m *Records) UseData(d api.ModuleData) { m.data = d }

// UseErasedSpace receives what clears the store's own files of what an erasure deletes from its
// tables. Without it nothing is cleared: that is for a store whose server owns its files.
func (m *Records) UseErasedSpace(r store.ErasedSpaceReclaimer) { m.erasedSpace = r }

// CheckHold evaluates tenant-wide + class + subject holds in ONE call (the single
// §4 matching rule shared with the sweep and the HTTP face). This read is
// advisory. Destructive store operations evaluate the committed authority
// again in their mutation transaction (disposition.go).
//
// The holds are the organization's policy, kept with no department, so they are read with the
// engine's authority (api.EngineAuthority), whoever asks: through the department confinement of
// a person placed in one, the hold table is refused, and that person's every folder edit was
// answered 503 legal_hold_unavailable instead of the 423 the hold decides. Only the decision
// leaves this function, never a hold row.
func (m *Records) CheckHold(ctx context.Context, tenant model.TenantID, sub HoldSubject) (HoldDecision, error) {
	if m == nil || m.data == nil {
		return HoldDecision{}, errors.New("compliance: legal hold check unavailable (no data handle)")
	}
	var dec HoldDecision
	err := m.data.View(api.EngineAuthority(ctx), tenant, func(sc store.Scope) error {
		var verr error
		dec, verr = EvalHolds(ctx, sc, sub)
		return verr
	})
	if err != nil {
		return HoldDecision{}, err
	}
	return dec, nil
}

// CheckHoldsInScope evaluates every subject in subs against one read of the
// tenant's active holds inside the caller-supplied scope (for example, inside
// store.DispositionBarrier).
func (m *Records) CheckHoldsInScope(ctx context.Context, sc store.Scope, subs []HoldSubject) ([]HoldDecision, error) {
	if m == nil || m.data == nil || sc == nil {
		return nil, errors.New("compliance: legal hold check unavailable (no data handle)")
	}
	return EvalHoldsBatch(ctx, sc, subs)
}

// DispositionPurge is the disposition of a purge schedule (modules/compliance retention.go).
const DispositionPurge = "purge"

// StoredPurgeSchedules counts the tenant's stored, enabled purge schedules. A Community engine
// applies none of them; its boot warns with this count (cmd/olivares).
func (m *Records) StoredPurgeSchedules(ctx context.Context, tenant model.TenantID) (int, error) {
	if m == nil || m.data == nil {
		return 0, errors.New("compliance: no data handle; cannot read retention schedules")
	}
	n := 0
	err := m.data.View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(RetentionPolicyKind)
		if err != nil {
			return err
		}
		recs, err := listAll(ctx, repo, eq(ColRPDisposition, DispositionPurge), eq(ColRPEnabled, true))
		n = len(recs)
		return err
	})
	return n, err
}

// AccountEraseOutcome is the honest result of the account leg of an erasure. An
// un-wired seam reports Attempted=false — the receipt records the gap, never a
// fabricated "account erased".
type AccountEraseOutcome struct {
	// Attempted reports a real adapter ran (false ⇒ the seam is not wired).
	Attempted bool `json:"attempted"`
	// Erased counts the user accounts anonymized.
	Erased int `json:"erased"`
	// Detail is short, non-sensitive prose (counts and reasons, never identifiers).
	Detail string `json:"detail,omitempty"`
}

// AccountEraser anonymizes engine user accounts (email/display-name/credential —
// the auth-partition PII carve-out of docs/SECURITY-HARDENING.md) for a data subject's identifiers.
// User rows live in the SYSTEM tenant behind store.AuthScope, unreachable from any
// module scope — only the composition root can adapt this (cmd, over
// Store.AuthMutate). The adapter MUST leave the global record of a user ANOTHER
// organization holds (one tenant's DSR cannot erase a principal shared with another)
// and say so, MUST answer an ErrErasureHeld when a legal hold names the account by any
// of its names, and MUST preserve the user id so ledger actors ("user:<id>") stay
// resolvable as tombstones, not dangling references — anonymize, never hard-delete.
// requestedBy and requestedByKind are the requesting principal and its actor kind, for
// the auth-partition self-audit (a token-authenticated principal must not be recorded
// as a human).
type AccountEraser interface {
	EraseAccount(ctx context.Context, tenant model.TenantID, refs []string, requestedBy, requestedByKind string) (AccountEraseOutcome, error)
}

// AccountHoldChecker is what an AccountEraser that knows the subject's accounts can also answer:
// whether a legal hold of tenant names one of them by any name the account has, not only by the
// identifiers in refs. It answers an ErrErasureHeld when one does. An erasure asks it before it
// deletes anything (AccountsHeld).
type AccountHoldChecker interface {
	AccountHeld(ctx context.Context, tenant model.TenantID, refs []string) error
}

// AccountsHeld answers an ErrErasureHeld when a legal hold names an account of key's subject by a
// name the erasure was not given (AccountHoldChecker). The holds that name the subject by one of
// the identifiers it was given are ErasureHeld's.
func (m *Records) AccountsHeld(ctx context.Context, tenant model.TenantID, key SubjectKey) error {
	checker, ok := m.accounts.(AccountHoldChecker)
	if !ok || key.Kind != ErasureSubjectUser {
		return nil
	}
	return checker.AccountHeld(ctx, tenant, key.Identifiers())
}

// NotWiredAccountEraser is the honest default: no account is touched and the
// receipt says so.
type NotWiredAccountEraser struct{}

func (NotWiredAccountEraser) EraseAccount(context.Context, model.TenantID, []string, string, string) (AccountEraseOutcome, error) {
	return AccountEraseOutcome{Attempted: false, Detail: "account eraser not wired; engine user accounts untouched"}, nil
}
