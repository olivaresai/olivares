// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// guardreshape.go executes a RESHAPE edge on PostgreSQL: the carried guard the predecessor
// edition declares is replaced by the one the target edition declares, inside the
// transaction that records the edition transition.
//
// HOW THE GUARD IS REPLACED, and why that statement. Measured on 15, 16, 17 and 18 (the lab,
// with the deny-closed fence installed): CREATE OR REPLACE TRIGGER that rebinds a guard to
// another function keeps the trigger's OID, fires NO sql_drop (the event trigger saw no
// dropped object), is accepted by the fence, and RESETS tgenabled from 'A' to 'O'. A DROP and
// a CREATE would fire sql_drop on a name ending in `_immutable`, which the fence refuses, so
// the replace is the one statement that works under the fence without an exception, and the
// enable state the guard had is restored by ENABLE ALWAYS in the same transaction. Nothing
// commits with the guard at 'O'.
//
// WHAT IS VERIFIED. Before the replace the guard must be EXACTLY the predecessor's declared
// object in a state that entry allows; afterwards it must be exactly the target's, in the
// state it had. A lookalike is refused, never "upgraded": replacing it would launder it.

// reshapeGuardsInTx replaces every guard the edge reshapes. An edge with no reshape does
// nothing.
func reshapeGuardsInTx(ctx context.Context, tx *sql.Tx, edge guardManifestEdge) error {
	for _, reshape := range edge.Reshapes {
		if err := reshapeGuardInTx(ctx, tx, reshape); err != nil {
			return fmt.Errorf("sqlstore: guard edition %d -> %d reshape of %s: %w",
				edge.From.CodeEpoch, edge.To.CodeEpoch, reshape.To.Key, err)
		}
	}
	return nil
}

func reshapeGuardInTx(ctx context.Context, tx *sql.Tx, reshape guardSpecReshape) error {
	key := reshape.To.Key
	if reshape.From.Key != key {
		return fmt.Errorf("the reshape names %s and %s", reshape.From.Key, key)
	}
	relation := quoteIdent(key.Schema) + "." + quoteIdent(key.Relation)
	// WHAT EACH STATEMENT OF THE RESHAPE LOCKS, from the reading to the commit:
	//
	//  1. The function fences (ALTER FUNCTION … COST <unchanged>, fenceSharedFunctionStatement)
	//     on the function the old guard executes and the one the new guard will: each updates
	//     its pg_proc row and holds that row lock to the commit, so a concurrent CREATE OR
	//     REPLACE FUNCTION or ALTER FUNCTION of either waits and then fails. No table lock.
	//     Taken first, functions before targets, in the order the guard close takes them.
	//  2. LOCK TABLE ONLY … IN ROW EXCLUSIVE MODE. LOCK checks privileges per mode, and every
	//     mode stronger than ROW EXCLUSIVE needs UPDATE, DELETE or TRUNCATE. The append-only
	//     revoke takes those from the application role, and in a single-role deployment the
	//     application role is the owner, so there no stronger mode is available (measured:
	//     SHARE ROW EXCLUSIVE was refused). In a split deployment the owner keeps DELETE on
	//     recording_frame and could take more; ROW EXCLUSIVE is the one mode every topology
	//     allows, and it is all the reshape needs. It conflicts with SHARE ROW
	//     EXCLUSIVE (CREATE TRIGGER, ALTER TABLE … ENABLE/DISABLE TRIGGER) and ACCESS EXCLUSIVE
	//     (DROP TRIGGER), so no other session changes the guard between the reading below and
	//     the commit. It does not conflict with ROW EXCLUSIVE, the mode INSERT, UPDATE and
	//     DELETE take, nor with SELECT: writers are not blocked while the guard is read and
	//     verified.
	//  3. CREATE OR REPLACE TRIGGER takes SHARE ROW EXCLUSIVE implicitly (an upgrade of the
	//     lock in 2, which needs no privilege), and 4. ALTER TABLE ONLY … ENABLE ALWAYS
	//     TRIGGER the same mode. From the rebind to the commit, writers of this relation WAIT:
	//     PostgreSQL requires that mode to change a trigger.
	//
	// No DROP TRIGGER (ACCESS EXCLUSIVE, and an sql_drop the deny-closed fence refuses) and no
	// CREATE OR REPLACE FUNCTION run here: the target's function is core v37's, already
	// created and verified.
	//
	// WHY THE SWAP IS SAFE FOR WRITERS. Both guards are BEFORE UPDATE OR DELETE triggers, so an
	// INSERT is admitted or refused by neither and only waits for the commit. An UPDATE or a
	// DELETE fires the guard bound when it executes: before the commit the shared function,
	// which refuses every one, after it the frame guard, which refuses every update and every
	// delete without a release. No statement can change a frame through the swap, and the
	// trigger never has a moment without a guard function: CREATE OR REPLACE keeps the one
	// trigger and its OID.
	fns := []guardFunctionForm{reshape.From.Definition.Function, reshape.To.Definition.Function}
	for _, fn := range fns {
		if _, err := tx.ExecContext(ctx, fenceSharedFunctionStatement(fn.Schema, fn.Name)); err != nil {
			return fmt.Errorf("fence the guard function %s.%s(): %w", fn.Schema, fn.Name, err)
		}
	}
	if _, err := tx.ExecContext(ctx, "LOCK TABLE ONLY "+relation+" IN ROW EXCLUSIVE MODE"); err != nil {
		return fmt.Errorf("lock %s: %w", relation, err)
	}
	before, err := projectGuardCatalogRow(ctx, tx, key)
	if err != nil {
		return err
	}
	if ok, diff := before.matchesCanonical(reshape.From); !ok {
		return fmt.Errorf("%w: the guard is not the one the predecessor edition declares, and replacing it would launder it: %s",
			ErrGuardManifestNoEdge, strings.Join(diff, "; "))
	}
	if !specAllowsLegacyState(reshape.From, before.EnableState) {
		return fmt.Errorf("%w: the guard is in state %q, which its entry does not allow (allowed: %s)",
			ErrGuardManifestNoEdge, before.EnableState, strings.Join(reshape.From.LegacyAllowedStates, ","))
	}
	fn := reshape.To.Definition.Function
	if _, err := tx.ExecContext(ctx, fmt.Sprintf(
		"CREATE OR REPLACE TRIGGER %s BEFORE UPDATE OR DELETE ON %s FOR EACH ROW EXECUTE FUNCTION %s.%s()",
		quoteIdent(key.Trigger), relation, quoteIdent(fn.Schema), quoteIdent(fn.Name))); err != nil {
		return fmt.Errorf("rebind the guard to %s.%s(): %w", fn.Schema, fn.Name, err)
	}
	if before.EnableState == guardStateAlways {
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("ALTER TABLE ONLY %s ENABLE ALWAYS TRIGGER %s",
			relation, quoteIdent(key.Trigger))); err != nil {
			return fmt.Errorf("restore the guard to ALWAYS: %w", err)
		}
	}
	after, err := projectGuardCatalogRow(ctx, tx, key)
	if err != nil {
		return err
	}
	if ok, diff := after.matchesCanonical(reshape.To); !ok {
		return fmt.Errorf("%w: the replaced guard is not the one the target edition declares: %s",
			ErrGuardManifestNoEdge, strings.Join(diff, "; "))
	}
	if after.EnableState != before.EnableState {
		return fmt.Errorf("%w: the replaced guard is in state %q where the guard it replaced was %q",
			ErrGuardManifestNoEdge, after.EnableState, before.EnableState)
	}
	return nil
}

// guardLineageSuperseded maps every carried guard the given edges reshape to the spec the
// last of those reshapes installed: what a historical rollout's closed object has become by
// the time the catalog stands where the edges end. Edges without a reshape add nothing.
func guardLineageSuperseded(edges ...[]guardManifestEdge) map[guardKey]guardSpec {
	var out map[guardKey]guardSpec
	for _, run := range edges {
		for _, edge := range run {
			for _, reshape := range edge.Reshapes {
				if out == nil {
					out = map[guardKey]guardSpec{}
				}
				out[reshape.To.Key] = reshape.To
			}
		}
	}
	return out
}
