// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"fmt"
	"strings"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Changing the key the authenticator app enrollments are sealed under (olivares keys
// rotate-totp). RekeyTOTPSeeds opens the seed of each enrollment with the key in effect and
// seals it again under the next one, in ONE transaction that also writes the record's entry:
// before the commit every seed opens with the current key, after it every seed opens with the
// next one. A seed never changes, so every person keeps the authenticator app they have. The
// caller holds both keys and decides which one the engine reads next.

// SealerKeyRotateAction is the record's action for a sealer key replaced by a new one that
// everything sealed under the old one was sealed under again.
const SealerKeyRotateAction = "keys.sealer.rotate"

// TOTPKeyState is what a read-only pass over the authenticator app enrollments found.
type TOTPKeyState struct {
	// Current is how many seeds open with the current key.
	Current int
	// Next is how many seeds the current key does not open and the next key does.
	Next int
	// Unopenable are the accounts whose seed neither key opens.
	Unopenable []model.ID
}

// TOTPUnopenableError reports the accounts whose enrollment neither key opens. The transaction
// that found them wrote nothing.
type TOTPUnopenableError struct{ Accounts []model.ID }

func (e *TOTPUnopenableError) Error() string {
	ids := make([]string, 0, len(e.Accounts))
	for _, id := range e.Accounts {
		ids = append(ids, id.String())
	}
	return fmt.Sprintf("auth: the authenticator app enrollment of %d account(s) opens with neither key: %s", len(ids), strings.Join(ids, ", "))
}

// TOTPSeedKeyState reads every enrollment once, in a read-only transaction, and counts which
// of the two keys opens its seed. It changes nothing. next may be nil.
func TOTPSeedKeyState(ctx context.Context, st authViewer, current, next TOTPSeedSealer) (TOTPKeyState, error) {
	if current == nil {
		return TOTPKeyState{}, ErrNoTOTPSealer
	}
	var state TOTPKeyState
	err := st.AuthView(ctx, func(as store.AuthScope) error {
		state = TOTPKeyState{}
		return store.WalkPages(ctx, as.TOTPCredentials().List, model.Query{Limit: rekeyPageSize}, rekeyMaxEntries,
			func(rows []model.TOTPCredential) error {
				for _, row := range rows {
					switch {
					case row.SeedSealed == "":
					case opensTOTPSeed(ctx, current, row):
						state.Current++
					case next != nil && opensTOTPSeed(ctx, next, row):
						state.Next++
					default:
						state.Unopenable = append(state.Unopenable, row.AccountID)
					}
				}
				return nil
			})
	})
	if err != nil {
		return TOTPKeyState{}, err
	}
	return state, nil
}

func opensTOTPSeed(ctx context.Context, sealer TOTPSeedSealer, row model.TOTPCredential) bool {
	seed, err := sealer.Open(ctx, model.SystemTenantID, row.SeedSealed)
	clear(seed)
	return err == nil
}

// RekeyTOTPSeeds seals the seed of every enrollment again under next, in one transaction that
// also writes one entry in the record with the actor, the count and the caller's meta (never key
// material). A seed that next already opens is left as it is; one that neither key opens ends the
// transaction with a TOTPUnopenableError and nothing is written. stillNext is asked last, before
// the commit: an error from it (the next key is no longer where the engine will read it) also
// leaves everything as it was. It returns how many enrollments next opens.
func RekeyTOTPSeeds(ctx context.Context, st store.Store, current, next TOTPSeedSealer, actor Principal, meta map[string]any, stillNext func() error) (int, error) {
	if current == nil || next == nil {
		return 0, ErrNoTOTPSealer
	}
	sealed := 0
	err := st.AuthMutate(ctx, func(as store.AuthScope) error {
		sealed = 0
		var unopenable []model.ID
		repo := as.TOTPCredentials()
		if err := store.WalkPages(ctx, repo.List, model.Query{Limit: rekeyPageSize}, rekeyMaxEntries,
			func(rows []model.TOTPCredential) error {
				for _, row := range rows {
					if row.SeedSealed == "" {
						continue
					}
					seed, err := current.Open(ctx, model.SystemTenantID, row.SeedSealed)
					if err != nil {
						if opensTOTPSeed(ctx, next, row) {
							sealed++
						} else {
							unopenable = append(unopenable, row.AccountID)
						}
						continue
					}
					row.SeedSealed, err = next.Seal(ctx, model.SystemTenantID, seed)
					if fp, ok := next.(SecretFingerprinter); ok && err == nil && isHexFingerprintHint(row.SeedHint) {
						b32 := []byte(totpB32.EncodeToString(seed))
						row.SeedHint = fp.Fingerprint(model.SystemTenantID, "totp.seed:"+row.AccountID.String(), b32)
						clear(b32)
					}
					clear(seed)
					if err != nil {
						return err
					}
					if _, err := repo.Update(ctx, row); err != nil {
						return err
					}
					sealed++
				}
				return nil
			}); err != nil {
			return err
		}
		if len(unopenable) > 0 {
			return &TOTPUnopenableError{Accounts: unopenable}
		}
		entry := map[string]any{}
		for k, v := range meta {
			entry[k] = v
		}
		entry["key"], entry["enrollments_resealed"] = "totp", sealed
		if err := metaAudit(ctx, as, actor, SealerKeyRotateAction, sealerKeyKind, "", entry); err != nil {
			return err
		}
		return stillNext()
	})
	if err != nil {
		return 0, err
	}
	return sealed, nil
}
