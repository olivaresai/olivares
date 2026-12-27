// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package store

import (
	"context"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store/internal/testhook"
)

// TransactionLocker is an OPTIONAL Scope capability for decisions that must be
// serialized across every process using the same database. The lock belongs to
// the surrounding View or Mutate transaction and is released by its commit or
// rollback; implementations must not use a session-scoped lock that can outlive
// the unit of work.
//
// This remains separate from Scope so stores and test fakes that cannot provide
// cluster-wide serialization stay source-compatible. Correctness-sensitive
// callers must fail closed when the capability is absent or LockTransaction
// fails.
type TransactionLocker interface {
	// LockTransaction serializes this transaction with every other transaction
	// using the same key. Implementations may treat it as a no-op when their
	// engine already serializes all writers, but a read-only scope must return
	// ErrReadOnly rather than claim to have acquired write authority.
	LockTransaction(ctx context.Context, key string) error
}

// DispositionLockKey is the LockTransaction key of tenant's disposition lock as a destruction
// takes it. A transaction that reads the legal holds and then changes rows no preservation
// descriptor covers takes it before that read, so no hold commits between the read and its
// commit. Destructions share the lock (DispositionBarrier and the deletion of preservation
// material take it the same way); only a change of what they read excludes them.
func DispositionLockKey(tenant model.TenantID) string {
	return "disposition:" + tenant.String()
}

// DispositionChangeLockKey is the LockTransaction key of the same lock as a change of what
// destructions read takes it: it waits for those running and keeps the next ones waiting until
// it commits. Placing or releasing a legal hold takes it by itself; a transaction that changes
// another rule a destruction asks (a folder's retention period) takes it before its first read.
func DispositionChangeLockKey(tenant model.TenantID) string {
	return "disposition-change:" + tenant.String()
}

// DispositionWaitTestHook returns the hook set by storetest.SetDispositionWaitTestHook, or nil.
// Store implementations call it where a preservation-authority write is about to wait.
func DispositionWaitTestHook() func(model.TenantID) {
	return testhook.DispositionWait()
}
