// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/core/internal/store/sqlstore"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// refusingSessions is a store whose sign-in transaction fails at the new session, while fail is set.
type refusingSessions struct {
	store.Store
	fail *bool
}

func (s refusingSessions) AuthMutate(ctx context.Context, fn func(store.AuthScope) error) error {
	return s.Store.AuthMutate(ctx, func(as store.AuthScope) error {
		if *s.fail {
			as = noNewSession{as}
		}
		return fn(as)
	})
}

type noNewSession struct{ store.AuthScope }

func (s noNewSession) Sessions() store.Repository[model.AuthSession] {
	return refusedCreate{s.AuthScope.Sessions()}
}

type refusedCreate struct {
	store.Repository[model.AuthSession]
}

func (refusedCreate) Create(context.Context, model.AuthSession) (model.AuthSession, error) {
	return model.AuthSession{}, errors.New("fixture: no session is created")
}

// The audit trail says that a recovery code was used when it was, and only then: a sign-in that
// fails after the code matched leaves the code and the trail as they were.
func TestARecoveryCodeIsRecordedAsUsedWhenItIsSpent(t *testing.T) {
	st, err := sqlstore.Open(t.Context(), store.Config{Engine: store.EngineSQLite, DSN: filepath.Join(t.TempDir(), "totp.db")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	fail := false
	f := newTOTPFixtureOn(t, refusingSessions{st, &fail})
	res, err := f.loginAs(f.user.Email)
	if err != nil {
		t.Fatal(err)
	}
	codes := f.enrolFactor(res.Token)
	state := func() (remaining, recorded int) {
		t.Helper()
		status, err := f.a.TOTPStatusOf(f.ctx, f.user.ID)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.AuthView(f.ctx, func(as store.AuthScope) error {
			return as.Audit().Walk(f.ctx, 1, func(e model.AuditEvent) error {
				if e.Action == "auth.totp.recovery_used" {
					recorded++
				}
				return nil
			})
		}); err != nil {
			t.Fatal(err)
		}
		return status.RecoveryCodesRemaining, recorded
	}
	complete := func() error {
		t.Helper()
		gated, err := f.loginAs(f.user.Email)
		if err != nil || !gated.RequiresMFA() {
			t.Fatalf("gated login = %+v, %v", gated, err)
		}
		_, _, err = f.a.CompleteTOTPLogin(f.ctx, gated.MFAToken, codes[0], "127.0.0.1", nil)
		return err
	}

	fail = true
	if err := complete(); err == nil {
		t.Fatal("a sign-in that creates no session succeeded")
	}
	fail = false
	if remaining, recorded := state(); remaining != 10 || recorded != 0 {
		t.Fatalf("after a sign-in that failed: %d codes remain and %d are recorded as used, want 10 and 0", remaining, recorded)
	}
	if err := complete(); err != nil {
		t.Fatalf("the same code in the next sign-in: %v", err)
	}
	if remaining, recorded := state(); remaining != 9 || recorded != 1 {
		t.Fatalf("after a sign-in with the code: %d codes remain and %d are recorded as used, want 9 and 1", remaining, recorded)
	}
}
