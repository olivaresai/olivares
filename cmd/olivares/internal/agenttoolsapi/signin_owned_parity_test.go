// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package agenttoolsapi

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

// unknownAccount is what the sessions module answers the login home of a reference no
// account has (sessions.ProviderLoginHome: provider profile not found).
type unknownAccount struct{}

func (unknownAccount) Error() string       { return "provider profile not found" }
func (unknownAccount) HTTPStatusCode() int { return 404 }

// TestAnOwnedAccountAnswersTheOperatorAsAnUnknownOne (dev row 4, row 38): the
// operator's sign-in routes never tell a person's own account from a reference no account
// has. Its status, a new start on it, and a code pasted into a login of the operator's on an
// account that then became a person's own each answer exactly what the same call answers
// for an unknown account (404 not_found, the same body), and the login ends the same way.
func TestAnOwnedAccountAnswersTheOperatorAsAnUnknownOne(t *testing.T) {
	const owned, unknown, claimed, deleted = "ppf_owned", "ppf_unknown", "ppf_claimed", "ppf_deleted"
	var mu sync.Mutex
	known := map[string]bool{owned: true, claimed: true, deleted: true}
	ownedBy := map[string]bool{owned: true}
	var module *Module
	call, home, _ := newSignInServerWithStore(t, func(m *Module, _ string) {
		module = m
		m.SetPersonOwned(func(_ context.Context, _ model.TenantID, ref string) (bool, error) {
			mu.Lock()
			defer mu.Unlock()
			return known[ref] && ownedBy[ref], nil
		})
	})
	root := filepath.Dir(home)
	module.SetLoginHome(func(ctx context.Context, tenant model.TenantID, driver, ref string) (string, string, error) {
		mu.Lock()
		gone := ref != "" && !known[ref]
		mu.Unlock()
		if gone {
			return "", "", unknownAccount{}
		}
		return testLoginHome(root)(ctx, tenant, driver, ref)
	})
	same := func(what string, ownedCode int, ownedBody map[string]any, unknownCode int, unknownBody map[string]any) {
		t.Helper()
		a, _ := json.Marshal(ownedBody)
		b, _ := json.Marshal(unknownBody)
		if ownedCode != unknownCode || string(a) != string(b) {
			t.Errorf("%s: a person's own account = %d %s, an unknown account = %d %s; want the same answer", what, ownedCode, a, unknownCode, b)
		}
		if unknownCode != 404 {
			t.Errorf("%s: an unknown account = %d %s, want 404", what, unknownCode, b)
		}
	}

	statusOf := func(ref string) (int, map[string]any) {
		return call("GET", "/v1/m/agenttools/sign-in?driver=claude&account_ref="+ref, nil)
	}
	oc, ob := statusOf(owned)
	uc, ub := statusOf(unknown)
	same("the status", oc, ob, uc, ub)

	startOn := func(ref string) (int, map[string]any) {
		return call("POST", "/v1/m/agenttools/sign-in", map[string]string{"driver": "claude", "account_ref": ref})
	}
	oc, ob = startOn(owned)
	uc, ub = startOn(unknown)
	same("a start", oc, ob, uc, ub)

	// The operator starts a login on two accounts nobody owns; then a person claims one and
	// the other is gone.
	flow := func(ref string) string {
		t.Helper()
		c, got := startOn(ref)
		if c != 202 || got["state"] != "needs_code" {
			t.Fatalf("the operator starts a login on %s = %d %v", ref, c, got)
		}
		return got["id"].(string)
	}
	onClaimed, onDeleted := flow(claimed), flow(deleted)
	mu.Lock()
	ownedBy[claimed] = true
	delete(known, deleted)
	mu.Unlock()
	paste := func(id string) (int, map[string]any) {
		return call("POST", "/v1/m/agenttools/sign-in/"+id+"/code", map[string]string{"code": "good-code"})
	}
	oc, ob = paste(onClaimed)
	uc, ub = paste(onDeleted)
	same("a pasted code", oc, ob, uc, ub)
	for _, id := range []string{onClaimed, onDeleted} {
		if c, got := call("GET", "/v1/m/agenttools/sign-in/"+id, nil); c != 404 {
			t.Errorf("the refused login %s = %d %v, want 404 (ended)", id, c, got)
		}
	}
}
