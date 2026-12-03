// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"crypto/hmac"
	"errors"
	"sort"
	"strings"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A way out when the store's key is lost.
//
// Once the store records its key's check value, a node with another key does not
// start (ConfirmSecretStoreKey), and that holds when the key is gone for good: no
// backup holds it and no node has it. ResetSecretStoreKey is the one way out, and
// only the host CLI calls it (olivares keys reset-store, the engine stopped, an
// actor and a reason): in ONE transaction it removes every stored secret the key in
// effect does not open, which nothing can open any more, removes the check value,
// and writes one entry in the record that says so. What the key in effect opens is
// kept as it is. The next start records the new key's check value. The secrets that
// were removed are entered again by IT, under the same names, so what was granted
// by name finds them.

// SecretStoreKeyResetAction is the record's action for a reset of the store's key.
const SecretStoreKeyResetAction = "secret.store_key.reset"

// ErrSecretStoreKeyNotLost refuses a reset while the key in effect is the store's: the
// one its check value records, or, on a store that records none, a key every stored
// secret opens with. Nothing is lost then, and nothing is removed.
var ErrSecretStoreKeyNotLost = errors.New("the store key in effect is the store's key, so nothing is lost and there is nothing to reset")

// ResetResult is what one ResetSecretStoreKey removed and kept. It never holds a value.
type ResetResult struct {
	// Removed names every stored secret the key in effect did not open, which the
	// reset removed, ordered by scope and name.
	Removed []RekeyEntry
	// Kept is how many stored secrets the key in effect opens, which stay.
	Kept int
	// CheckValueCleared says the store recorded a check value, which the reset removed.
	CheckValueCleared bool
}

// RemovedByKind counts Removed by the kind of secret its name says: the part before
// the first '/' (env, credential, mcp, connection, vault, …), or "secret" for a name
// without one.
func (r ResetResult) RemovedByKind() map[string]int {
	out := map[string]int{}
	for _, e := range r.Removed {
		out[secretKindOf(e.Name)]++
	}
	return out
}

func secretKindOf(name string) string {
	if kind, _, ok := strings.Cut(name, "/"); ok && kind != "" {
		return kind
	}
	return "secret"
}

// ResetSecretStoreKey removes, in one transaction, every stored secret that sealer
// (the key in effect) does not open and the store's check value, and writes one
// entry in the record (SecretStoreKeyResetAction) with the actor, the counts by kind
// and the caller's meta. It refuses with ErrSecretStoreKeyNotLost, and writes
// nothing, while the key in effect is the store's. meta is the caller's non-secret context
// (the reason); it must never carry key material.
func ResetSecretStoreKey(ctx context.Context, st store.Store, sealer SecretSealer, actor Principal, meta map[string]any) (ResetResult, error) {
	if sealer == nil {
		return ResetResult{}, ErrNoSecretSealer
	}
	var res ResetResult
	err := st.AuthMutate(ctx, func(as store.AuthScope) error {
		// The result restarts with the transaction: a store that retries the callback
		// must not report what an attempt it rolled back found.
		res = ResetResult{}
		secrets := as.Secrets()
		var remove []model.SecretEntry
		var check model.SecretEntry
		recorded := false
		walk := store.WalkPages(ctx, secrets.List, model.Query{Limit: rekeyPageSize}, rekeyMaxEntries,
			func(rows []model.SecretEntry) error {
				for _, row := range rows {
					if isSecretKeyCheck(row) {
						check, recorded = row, true
						continue
					}
					value, oerr := sealer.Open(ctx, row.Scope, row.ValueSealed)
					clear(value)
					if oerr == nil {
						res.Kept++
						continue
					}
					remove = append(remove, row)
				}
				return nil
			})
		if walk != nil {
			return walk
		}
		ours := false
		if recorded {
			if v, named := keyCheckOf(sealer); named && hmac.Equal([]byte(check.ValueSealed), []byte(v)) {
				ours = true
			}
		}
		// The store records this key: whatever it does not open was not sealed under a
		// lost key, and a reset must never remove a secret the store's own key holds.
		if ours || (!recorded && len(remove) == 0) {
			return ErrSecretStoreKeyNotLost
		}
		for _, row := range remove {
			if err := secrets.Delete(ctx, row.ID); err != nil {
				return err
			}
			res.Removed = append(res.Removed, RekeyEntry{Scope: row.Scope, Name: row.Name})
		}
		if recorded {
			if err := secrets.Delete(ctx, check.ID); err != nil {
				return err
			}
			res.CheckValueCleared = true
		}
		sort.Slice(res.Removed, func(i, j int) bool {
			a, b := res.Removed[i], res.Removed[j]
			if a.Scope != b.Scope {
				return a.Scope < b.Scope
			}
			return a.Name < b.Name
		})
		entry := map[string]any{}
		for k, v := range meta {
			entry[k] = v
		}
		entry["entries_removed"] = len(res.Removed)
		entry["entries_kept"] = res.Kept
		entry["check_value_cleared"] = res.CheckValueCleared
		entry["removed_by_kind"] = res.RemovedByKind()
		return metaAudit(ctx, as, actor, SecretStoreKeyResetAction, secretEntryKind, "", entry)
	})
	if err != nil {
		return ResetResult{}, err
	}
	return res, nil
}
