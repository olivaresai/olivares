// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The ways the step-up policy read can go wrong, and the normal one.
const (
	policyReadAnswers int32 = iota
	policyReadFails
	policyReadHangs
)

// policyReadStore is a store whose administrative step-up policy read (AuthPolicy().List)
// fails, or does not answer until its caller gives up, while mode says so. Every other read
// and every write is the store's own.
type policyReadStore struct {
	store.Store
	mode *atomic.Int32
}

func (s policyReadStore) AuthView(ctx context.Context, fn func(store.AuthScope) error) error {
	return s.Store.AuthView(ctx, func(as store.AuthScope) error { return fn(policyReadScope{as, s.mode}) })
}

type policyReadScope struct {
	store.AuthScope
	mode *atomic.Int32
}

func (s policyReadScope) AuthPolicy() store.Repository[model.AuthPolicy] {
	return policyReadRepo{s.AuthScope.AuthPolicy(), s.mode}
}

type policyReadRepo struct {
	store.Repository[model.AuthPolicy]
	mode *atomic.Int32
}

func (r policyReadRepo) List(ctx context.Context, q model.Query) ([]model.AuthPolicy, model.Page, error) {
	switch r.mode.Load() {
	case policyReadFails:
		return nil, model.Page{}, errors.New("the database did not answer")
	case policyReadHangs:
		<-ctx.Done()
		return nil, model.Page{}, ctx.Err()
	}
	return r.Repository.List(ctx, q)
}

// A step-up gate that cannot read the deployment's step-up policy fails closed and says why:
// 503 policy_unavailable with Retry-After, never 403 step_up_required (its remedy, a passkey
// or an authenticator code, sends the person after the wrong cause), and never the change.
// Race-full 44501725313 met it as a DR test's «requires a verified hardware authenticator
// (AAL3)» on a loaded runner, where no policy was saved at all.
func TestAStepUpGateThatCannotReadThePolicyAnswers503(t *testing.T) {
	t.Cleanup(auth.SetStepUpCacheTTLForTest(0))
	var mode atomic.Int32
	h := newHarnessOptsFromStoreSource(t, harnessStoreSource{open: func(t *testing.T) store.Store {
		return policyReadStore{Store: defaultHarnessStore(t), mode: &mode}
	}}, nil)
	admin := h.adminLogin()
	create := func(email string) resp {
		return h.do("POST", "/v1/users", admin, map[string]any{"email": email, "password": "supersecret2"}, nil)
	}
	// No policy is saved: the gate asks nothing beyond the sign-in.
	if r := create("first@x.io"); r.code != http.StatusCreated {
		t.Fatalf("precondition: creating a user with a readable policy = %d %s", r.code, r.raw)
	}
	for _, c := range []struct {
		name  string
		mode  int32
		email string
	}{
		{"a policy read that fails", policyReadFails, "failed@x.io"},
		{"a policy read slower than its bound", policyReadHangs, "slow@x.io"},
	} {
		t.Run(c.name, func(t *testing.T) {
			mode.Store(c.mode)
			r := create(c.email)
			mode.Store(policyReadAnswers)
			code, _ := r.body["error"].(map[string]any)["code"].(string)
			if r.code != http.StatusServiceUnavailable || code != "policy_unavailable" {
				t.Errorf("= %d %s, want 503 policy_unavailable", r.code, r.raw)
			}
			if r.hdr.Get("Retry-After") == "" {
				t.Errorf("no Retry-After on the refusal: %v", r.hdr)
			}
			for _, lie := range []string{"step_up_required", "hardware authenticator", "AAL3"} {
				if strings.Contains(r.raw, lie) {
					t.Errorf("the refusal says %q, which is not why it was refused: %s", lie, r.raw)
				}
			}
			if !strings.Contains(r.raw, "step-up policy could not be read") {
				t.Errorf("the refusal does not name the policy read: %s", r.raw)
			}
			// Nothing was changed: the account was not created.
			if l := h.do("POST", "/v1/auth/login", "", map[string]any{"email": c.email, "password": "supersecret2"}, nil); l.code == http.StatusOK {
				t.Errorf("the refused request created %s: login = %d", c.email, l.code)
			}
		})
	}
	// Readable again: the same request goes through.
	if r := create("after@x.io"); r.code != http.StatusCreated {
		t.Errorf("after the policy can be read again = %d %s", r.code, r.raw)
	}
}
