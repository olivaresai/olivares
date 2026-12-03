// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"errors"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// totpResetAuditStore keeps the real transaction and repositories and controls
// only the result of the auth.totp.reset append.
type totpResetAuditStore struct {
	store.Store
	appendError error
	drop        bool
}

func (s *totpResetAuditStore) AuthMutate(ctx context.Context, fn func(store.AuthScope) error) error {
	return s.Store.AuthMutate(ctx, func(as store.AuthScope) error {
		return fn(passwordChangeScope{AuthScope: as, AuthUserAuthorityWriter: as.(store.AuthUserAuthorityWriter), AuthPrincipalEvidenceScope: as.(store.AuthPrincipalEvidenceScope), TransactionLocker: as.(store.TransactionLocker), audit: totpResetAudit{AuditLog: as.Audit(), owner: s}})
	})
}

type totpResetAudit struct {
	store.AuditLog
	owner *totpResetAuditStore
}

func (a totpResetAudit) Append(ctx context.Context, draft model.AuditDraft) (model.AuditEvent, error) {
	if draft.Action == "auth.totp.reset" {
		if a.owner.drop {
			return model.AuditEvent{}, nil
		}
		if a.owner.appendError != nil {
			return model.AuditEvent{}, a.owner.appendError
		}
	}
	return a.AuditLog.Append(ctx, draft)
}

func totpResetState(t *testing.T, f *totpFixture, accountID model.ID) (factors, resets int) {
	t.Helper()
	if err := f.st.AuthView(f.ctx, func(as store.AuthScope) error {
		rows, _, err := as.TOTPCredentials().List(f.ctx, model.Query{
			Filters: []model.Filter{{Column: "account_id", Op: model.OpEq, Value: accountID.String()}},
		})
		if err != nil {
			return err
		}
		factors = len(rows)
		return as.Audit().Walk(f.ctx, 0, func(event model.AuditEvent) error {
			if event.Action == "auth.totp.reset" && event.TargetID == accountID {
				resets++
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	return factors, resets
}

// An administrator's factor reset and its ledger entry commit together: when
// the entry cannot be written the reset is refused and the factor stays.
func TestTOTPAdminResetRefusedWithoutLedgerEntry(t *testing.T) {
	for _, cause := range []string{"append-error", "zero-sequence"} {
		t.Run(cause, func(t *testing.T) {
			f := newTOTPFixture(t)
			res, _ := f.loginAs(f.user.Email)
			f.enrolFactor(res.Token)

			st := &totpResetAuditStore{Store: f.st}
			a := auth.NewAuthenticator(st, nil).WithTOTPSeedSealer(f.sealer)
			failure := errors.New("injected TOTP reset audit append failure")
			want := failure
			if cause == "zero-sequence" {
				st.drop = true
				want = store.ErrDirectoryUnavailable
			} else {
				st.appendError = failure
			}
			admin := auth.Principal{Kind: auth.KindUser, UserID: f.admin.ID, CredID: model.NewID(), Superadmin: true, AAL: auth.AAL3}
			if err := a.ResetTOTP(f.ctx, admin, f.user.ID); !errors.Is(err, want) {
				t.Fatalf("reset without ledger entry = %v, want %v", err, want)
			}
			if factors, resets := totpResetState(t, f, f.user.ID); factors != 1 || resets != 0 {
				t.Fatalf("after refused reset: factors=%d resets=%d, want 1 and 0", factors, resets)
			}
			gated, err := f.loginAs(f.user.Email)
			if err != nil || !gated.RequiresMFA() {
				t.Fatalf("login after refused reset = %+v, %v; want the factor still asked", gated, err)
			}

			st.drop, st.appendError = false, nil
			if err := a.ResetTOTP(f.ctx, admin, f.user.ID); err != nil {
				t.Fatalf("reset: %v", err)
			}
			if factors, resets := totpResetState(t, f, f.user.ID); factors != 0 || resets != 1 {
				t.Fatalf("after reset: factors=%d resets=%d, want 0 and 1", factors, resets)
			}
		})
	}
}
