// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Setup closes for good once any account exists, decided from the accounts themselves and
// never from the token file. A restored server holds its administrators, and the setup
// token the replacement machine minted at its own first start is still on disk: that
// token must open nothing. It is refused (409 setup_complete) before the password or any
// organization is looked at, so nothing is created; a wrong token keeps its 403.
func TestSetupIsClosedOnceAnAccountExistsWhateverTokenIsOnDisk(t *testing.T) {
	h := newHarness(t)
	if r := h.do("POST", "/v1/setup", "", map[string]any{
		"token": h.setupTok, "email": "root@x.io", "password": "supersecret1",
	}, nil); r.code != http.StatusCreated {
		t.Fatalf("setup = %d %s", r.code, r.raw)
	}
	// The leftover: a valid setup token on disk while an administrator exists.
	leftover, created, err := h.setupTokFile.Ensure()
	if err != nil || !created {
		t.Fatalf("mint the leftover token: created=%v err=%v", created, err)
	}
	orgsBefore, usersBefore := len(h.storedOrgs()), h.userCount()

	for name, body := range map[string]map[string]any{
		"a weak password":  {"token": leftover, "email": "second@x.io", "password": "x"},
		"a valid password": {"token": leftover, "email": "second@x.io", "password": "supersecret2", "organization": "Second Owner"},
	} {
		r := h.do("POST", "/v1/setup", "", body, nil)
		if r.code != http.StatusConflict {
			t.Errorf("%s: setup = %d %s, want 409 setup_complete", name, r.code, r.raw)
			continue
		}
		if e, _ := r.body["error"].(map[string]any); e == nil || e["code"] != "setup_complete" {
			t.Errorf("%s: error = %v, want setup_complete", name, r.body["error"])
		}
	}
	if r := h.do("POST", "/v1/setup", "", map[string]any{"token": "olst_not-a-token", "email": "second@x.io", "password": "supersecret2"}, nil); r.code != http.StatusForbidden {
		t.Errorf("a wrong token: setup = %d %s, want 403 as before", r.code, r.raw)
	}
	if got := len(h.storedOrgs()); got != orgsBefore {
		t.Errorf("organizations after the refused setups = %d, want %d", got, orgsBefore)
	}
	if got := h.userCount(); got != usersBefore {
		t.Errorf("accounts after the refused setups = %d, want %d", got, usersBefore)
	}
}

func (h *harness) userCount() int {
	h.t.Helper()
	ctx := context.Background()
	n := 0
	if err := h.st.AuthView(ctx, func(as store.AuthScope) error {
		us, _, err := as.Users().List(ctx, model.Query{Limit: 100})
		n = len(us)
		return err
	}); err != nil {
		h.t.Fatalf("count accounts: %v", err)
	}
	return n
}
