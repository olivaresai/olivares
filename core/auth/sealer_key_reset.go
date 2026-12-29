// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// SealerKeyResetAction is the record's action for a start over with a new sealer key after
// the one the store's values were sealed under was lost (olivares keys reset-sealer).
const SealerKeyResetAction = "keys.sealer.reset"

// sealerKeyKind is the record's target kind of a sealer key reset.
const sealerKeyKind = model.Kind("core.sealer_key")

// ResetSealerKey records, in one transaction, that the sealer key of purpose ("totp", "sso",
// "eventing") is lost and a new one takes its place, with the actor and the caller's meta
// (non-secret: the reason, the counts). For the TOTP key it also removes every authenticator
// app enrollment and its recovery codes: nothing can verify them any more, and while they
// stay their people cannot sign in. It returns the accounts whose enrollment it removed.
func ResetSealerKey(ctx context.Context, st store.Store, actor Principal, purpose string, meta map[string]any) ([]model.ID, error) {
	var removed []model.ID
	err := st.AuthMutate(ctx, func(as store.AuthScope) error {
		removed = nil
		if purpose == "totp" {
			creds, err := drainList(ctx, as.TOTPCredentials().List, model.Query{Limit: rekeyPageSize})
			if err != nil {
				return err
			}
			seen := map[model.ID]bool{}
			for _, c := range creds {
				if err := as.TOTPCredentials().Delete(ctx, c.ID); err != nil {
					return err
				}
				if !seen[c.AccountID] {
					seen[c.AccountID] = true
					removed = append(removed, c.AccountID)
				}
			}
			codes, err := drainList(ctx, as.TOTPRecoveryCodes().List, model.Query{Limit: rekeyPageSize})
			if err != nil {
				return err
			}
			for _, c := range codes {
				if err := as.TOTPRecoveryCodes().Delete(ctx, c.ID); err != nil {
					return err
				}
			}
		}
		entry := map[string]any{}
		for k, v := range meta {
			entry[k] = v
		}
		entry["key"] = purpose
		if purpose == "totp" {
			entry["enrollments_removed"] = len(removed)
		}
		return metaAudit(ctx, as, actor, SealerKeyResetAction, sealerKeyKind, "", entry)
	})
	if err != nil {
		return nil, err
	}
	return removed, nil
}

// SealerKeyRotateRequestedAction is the record's action for a rotation asked for whose files are
// not in the store: it is written before they change, and SealerKeyRotateAction after.
const SealerKeyRotateRequestedAction = "keys.sealer.rotate.requested"

// RecordSealerKeyRotation writes one entry in the record about the rotation of the key of purpose
// ("erasure"), which is not in the store, with the actor and the caller's meta (never key material).
func RecordSealerKeyRotation(ctx context.Context, st store.Store, actor Principal, action, purpose string, meta map[string]any) error {
	return st.AuthMutate(ctx, func(as store.AuthScope) error {
		entry := map[string]any{"key": purpose}
		for k, v := range meta {
			entry[k] = v
		}
		return metaAudit(ctx, as, actor, action, sealerKeyKind, "", entry)
	})
}
