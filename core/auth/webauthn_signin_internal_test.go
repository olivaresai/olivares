// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/internal/store/sqlstore"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// tombstoneScope answers as the store would for an account, or a passkey, that
// carries a deletion tombstone: the row still reads, with DeletedAt set. Every
// other login producer refuses such an account, so the passkey sign-in must too,
// both where it loads the account and inside the session's own transaction.
type tombstoneScope struct {
	store.AuthScope
	user, credential bool
}

func (s tombstoneScope) LockTransaction(ctx context.Context, key string) error {
	return s.AuthScope.(store.TransactionLocker).LockTransaction(ctx, key)
}

func (s tombstoneScope) Users() store.MutableRepository[model.User] {
	return tombstoneUsers{s.AuthScope.Users(), s.user}
}

func (s tombstoneScope) WebAuthnCredentials() store.Repository[model.WebAuthnCredential] {
	return tombstoneCredentials{s.AuthScope.WebAuthnCredentials(), s.credential}
}

var tombstone = model.NewTimestamp(time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC))

type tombstoneUsers struct {
	store.MutableRepository[model.User]
	deleted bool
}

func (r tombstoneUsers) Get(ctx context.Context, id model.ID) (model.User, error) {
	u, err := r.MutableRepository.Get(ctx, id)
	if err == nil && r.deleted {
		u.DeletedAt = &tombstone
	}
	return u, err
}

type tombstoneCredentials struct {
	store.Repository[model.WebAuthnCredential]
	deleted bool
}

func (r tombstoneCredentials) List(ctx context.Context, q model.Query) ([]model.WebAuthnCredential, model.Page, error) {
	rows, next, err := r.Repository.List(ctx, q)
	if r.deleted {
		for i := range rows {
			rows[i].DeletedAt = &tombstone
		}
	}
	return rows, next, err
}

func TestPasskeySignInRefusesADeletedAccountOrPasskey(t *testing.T) {
	ctx := context.Background()
	st, err := sqlstore.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: filepath.Join(t.TempDir(), "passkey.db"), Debug: true}, nil)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	user, err := NewAuthenticator(st, nil).BootstrapSuperadmin(ctx, "root@x.io", "bootstrap-pass-123")
	if err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
		_, err := as.WebAuthnCredentials().Create(ctx, model.WebAuthnCredential{
			UserID: user.ID, CredentialID: "cGFzc2tleQ", Credential: []byte("{}"), RPID: "example.com",
		})
		return err
	}); err != nil {
		t.Fatalf("passkey row: %v", err)
	}
	for _, tc := range []struct {
		name  string
		scope func(store.AuthScope) store.AuthScope
		want  error
	}{
		{"an active account and its passkey", func(as store.AuthScope) store.AuthScope { return as }, nil},
		{"a deleted account", func(as store.AuthScope) store.AuthScope { return tombstoneScope{AuthScope: as, user: true} }, ErrInvalidCredentials},
		{"a deleted passkey", func(as store.AuthScope) store.AuthScope { return tombstoneScope{AuthScope: as, credential: true} }, ErrInvalidCredentials},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := st.AuthMutate(ctx, func(as store.AuthScope) error {
				return verifyPasskeySignInTx(ctx, tc.scope(as), user.ID, "cGFzc2tleQ")
			})
			if !errors.Is(err, tc.want) && (tc.want != nil || err != nil) {
				t.Fatalf("the session's transaction check = %v, want %v", err, tc.want)
			}
		})
	}
	// Where the ceremony loads the account by its user handle, a deleted account
	// is refused as an inactive one is.
	err = st.AuthView(ctx, func(as store.AuthScope) error {
		_, _, err := loadWebAuthnUser(ctx, tombstoneScope{AuthScope: as, user: true}, user.ID)
		return err
	})
	if !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("loading a deleted account for a passkey ceremony = %v, want ErrUnauthenticated", err)
	}
}
