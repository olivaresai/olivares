// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// POST /v1/users with a password marks the new account "choose your own
// password first": every route but the change answers 403 until the person
// changes it. The fixtures create a person that way and then sign in as them,
// so each of them clears the mark the way a person who had already chosen their
// own password would have; the forced change itself is tested in core/api and in
// TestEveryListenerRefusesAPasswordSomeoneElseTyped.

// chosenOwnPassword clears the mark on the account with this id.
func chosenOwnPassword(t testing.TB, st store.Store, id string) {
	t.Helper()
	if id == "" {
		t.Fatal("chosenOwnPassword: no account id")
	}
	ctx := context.Background()
	if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
		u, err := as.Users().Get(ctx, model.ID(id))
		if err != nil {
			return err
		}
		u.PasswordChangeRequired = false
		_, err = as.Users().Update(ctx, u)
		return err
	}); err != nil {
		t.Fatalf("clear the typed-password mark: %v", err)
	}
}

// chosenOwnPasswordAfter clears the mark when the answer to a request is the
// creation of an account through POST /v1/users, and does nothing otherwise.
func chosenOwnPasswordAfter(t testing.TB, st store.Store, method, path string, code int, raw []byte) {
	t.Helper()
	if method != http.MethodPost || path != "/v1/users" || code != http.StatusCreated {
		return
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &created); err != nil {
		t.Fatalf("decode the created account: %v", err)
	}
	chosenOwnPassword(t, st, created.ID)
}
