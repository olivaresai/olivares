// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package agenttoolsapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Every act of a person's sign-in of their own account is audited,
// with the person as the actor: the start, the code they hand in and a cancel. The code is
// never in the record.
func TestEveryActOfAnOwnSignInIsAudited(t *testing.T) {
	const owned = "ppf_ana"
	var module *Module
	_, home, st := newSignInServerWithStore(t, func(m *Module, _ string) {
		module = m
		m.SetPersonOwned(func(_ context.Context, _ model.TenantID, ref string) (bool, error) { return ref == owned, nil })
	})
	tenant := model.TenantID(filepath.Base(home))
	avery := model.NewID()
	mc := api.ModuleContext{Tenant: tenant, Principal: auth.Principal{Kind: auth.KindUser, UserID: avery}, Data: api.NewScopedData(st, tenant)}
	start := func() string {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/", bytes.NewReader(nil))
		module.OwnSignInStart(w, r, mc, "claude", owned, avery.String(), nil)
		if w.Code != 202 {
			t.Fatalf("Avery starts her own sign-in = %d %s", w.Code, w.Body)
		}
		var flow map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &flow)
		return flow["id"].(string)
	}
	first := start()
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/", strings.NewReader(`{"code":"pasted-secret-code"}`))
	r.Header.Set("Content-Type", "application/json")
	module.OwnSignInCode(w, r, mc, owned, avery.String(), first)
	if w.Code != 202 {
		t.Fatalf("Avery hands in her code = %d %s", w.Code, w.Body)
	}
	second := start()
	w = httptest.NewRecorder()
	module.OwnSignInCancel(w, httptest.NewRequest("DELETE", "/", nil), mc, owned, avery.String(), second)
	if w.Code != 200 {
		t.Fatalf("Avery cancels her sign-in = %d %s", w.Code, w.Body)
	}

	seen := map[string]int{}
	if err := st.View(context.Background(), tenant, func(sc store.Scope) error {
		// A walked event carries no Meta (the stored canonical string is authoritative,
		// model.AuditEvent): the record's details are read as the ledger stores them.
		walker, ok := sc.Audit().(store.CanonicalWalker)
		if !ok {
			t.Fatal("the store's audit log does not read its stored metadata")
		}
		return walker.WalkCanonical(context.Background(), 0, func(ev model.AuditEvent, metaCanonical string, _ []byte) error {
			if !strings.HasPrefix(ev.Action, "agenttools.signin.") {
				return nil
			}
			// A failure names the action and the assertion only: the stored metadata is never printed.
			if strings.Contains(metaCanonical, "pasted-secret-code") {
				t.Errorf("the audit record %s holds the pasted code", ev.Action)
			}
			if ev.Actor != "user:"+avery.String() {
				t.Errorf("the audit record %s names %q, want Avery", ev.Action, ev.Actor)
			}
			if !strings.Contains(metaCanonical, owned) {
				t.Errorf("the audit record %s does not name the account", ev.Action)
			}
			seen[ev.Action]++
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	for action, want := range map[string]int{"agenttools.signin.start": 2, "agenttools.signin.code": 1, "agenttools.signin.cancel": 1} {
		if seen[action] != want {
			t.Errorf("%s audited %d times, want %d (all: %v)", action, seen[action], want, seen)
		}
	}
}
