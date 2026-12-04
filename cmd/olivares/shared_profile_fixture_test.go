// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions"
)

var testSessionsByStore sync.Map

func init() {
	onBootEngine = func(eng *engine) {
		noteTestSessions(eng.store, eng.sessionsMod)
	}
}

func noteTestSessions(st store.Store, sm *sessions.Module) {
	if st != nil && sm != nil {
		testSessionsByStore.Store(st, sm)
	}
}

func forgetTestSessions(st store.Store) {
	if st != nil {
		testSessionsByStore.Delete(st)
	}
}

// ownProfile makes the profile ref the administrator's own login: their subscription seat,
// on which only they run sessions (EDITIONS P1, P5). Fixtures whose administrator launches on
// a tool's own login nobody owns would otherwise launch on a seat nobody was given, which
// the launch refuses on a server of more than one person (provider_profile_seat.go). The row
// names the administrator's account, so it is written under that account's directory
// authority, as every writer of such a row is.
func ownProfile(t testing.TB, h *harness, ref string) {
	t.Helper()
	var who struct {
		UserID string `json:"user_id"`
	}
	if code := h.reqInto("GET", "/v1/auth/whoami", h.adminToken, h.tenantA, nil, &who); code != http.StatusOK || who.UserID == "" {
		t.Fatalf("own profile %s: whoami = %d user_id=%q", ref, code, who.UserID)
	}
	admin := model.ID(who.UserID)
	ctx := context.Background()
	tenant := model.TenantID(h.tenantA)
	mutate := func(fn func(store.Scope) error) error { return h.st.Mutate(ctx, tenant, fn) }
	if err := auth.FencedWrite(ctx, h.authr, tenant, []model.ID{admin}, auth.FenceDirectory, mutate, func(sc store.Scope, _ bool) error {
		repo, err := sc.Ext("sessions.provider_profile")
		if err != nil {
			return err
		}
		recs, _, err := repo.List(ctx, model.Query{Filters: []model.Filter{{Column: "profile_ref", Op: model.OpEq, Value: ref}}, Limit: 1})
		if err != nil {
			return err
		}
		if len(recs) == 0 {
			return fmt.Errorf("profile %s not found", ref)
		}
		rec := recs[0]
		rec["owner_ref"] = admin.String()
		rec["isolation_level"] = sessions.AccountIsolationDedicated
		_, err = repo.Update(ctx, rec)
		return err
	}); err != nil {
		t.Fatalf("own profile %s: %v", ref, err)
	}
}

// A vendor's own sign-in is never shared (EDITIONS P5). Fixtures that test MCP reach,
// skills targeting, department assignments or session hooks on a Claude profile open to
// every launcher bind the fixture profile to a shared organization provider key, so they
// exercise their own subject under per-launcher private homes without sharing a vendor login.
func shareProfile(t testing.TB, st store.Store, tenant model.TenantID, ref string) {
	t.Helper()
	ctx := context.Background()
	v, ok := testSessionsByStore.Load(st)
	if !ok {
		t.Fatalf("share profile %s: no sessions module registered for store", ref)
	}
	sm := v.(*sessions.Module)
	actor, err := auth.NewLocalOperator(auth.LocalOperator{Subject: "fixture", Via: "test", Reason: "share profile"})
	if err != nil {
		t.Fatalf("share profile actor %s: %v", ref, err)
	}
	prv, err := sm.CreateProviderRecord(ctx, tenant, sessions.CreateProviderRecordInput{
		Kind:        sessions.ProviderKindAnthropic,
		DisplayName: "Shared fixture key " + ref,
		APIKey:      "sk-ant-fixture-0123456789",
		Actor:       actor,
	})
	if err != nil {
		t.Fatalf("share profile create key %s: %v", ref, err)
	}
	if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
		prevRepo, err := sc.Ext("sessions.provider_record")
		if err != nil {
			return err
		}
		precs, _, err := prevRepo.List(ctx, model.Query{Filters: []model.Filter{{Column: "provider_ref", Op: model.OpEq, Value: prv.Ref}}, Limit: 1})
		if err != nil || len(precs) == 0 {
			t.Fatalf("provider record %s: %v", prv.Ref, err)
		}
		prec := precs[0]
		prec["shared"] = true
		if _, err := prevRepo.Update(ctx, prec); err != nil {
			return err
		}

		repo, err := sc.Ext("sessions.provider_profile")
		if err != nil {
			return err
		}
		recs, _, err := repo.List(ctx, model.Query{Filters: []model.Filter{{Column: "profile_ref", Op: model.OpEq, Value: ref}}, Limit: 1})
		if err != nil || len(recs) == 0 {
			t.Fatalf("profile %s: %v", ref, err)
		}
		rec := recs[0]
		rec["auth_source"] = sessions.AuthSourceManagedInjection
		rec["provider_record_ref"] = prv.Ref
		rec["shared_provider"] = true
		_, err = repo.Update(ctx, rec)
		return err
	}); err != nil {
		t.Fatalf("share profile: %v", err)
	}
}
