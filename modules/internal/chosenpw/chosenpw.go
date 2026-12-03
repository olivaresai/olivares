// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package chosenpw lets module test fixtures act as a person who already chose
// their own password.
//
// POST /v1/users with a password marks the new account "choose your own
// password first": until the person changes it, every route but the change
// answers 403. The module harnesses create a person that way and then sign in
// as them to exercise a route, so each harness calls AfterRequest on the
// answer; the tests of the forced change itself live in core/api.
package chosenpw

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// AfterRequest clears the mark on the account a successful POST /v1/users just
// created. Any other request is left alone. body is the decoded JSON answer.
func AfterRequest(t testing.TB, st store.Store, method, path string, code int, body map[string]any) {
	t.Helper()
	if method != http.MethodPost || path != "/v1/users" || code != http.StatusCreated {
		return
	}
	id, _ := body["id"].(string)
	if id == "" {
		return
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

// AfterRaw is AfterRequest for a harness that keeps the answer as raw JSON.
func AfterRaw(t testing.TB, st store.Store, method, path string, code int, raw []byte) {
	t.Helper()
	if method != http.MethodPost || path != "/v1/users" || code != http.StatusCreated {
		return
	}
	var created map[string]any
	if err := json.Unmarshal(raw, &created); err != nil {
		t.Fatalf("decode the created account: %v", err)
	}
	AfterRequest(t, st, method, path, code, created)
}
