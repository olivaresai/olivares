// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package governance_test

import (
	"context"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The Community router has no routine-policy operation, even when storage contains a policy.
// The route gate answers every one of them from its table: 403 edition_required naming
// Engineer and the capability, never the stored record, and the router's 404 never (a
// published URL does not turn into a 404).
func TestCommunityDoesNotRegisterStoredRoutinePolicies(t *testing.T) {
	// The Community composition's gate: the route table at Community, with the reads of the
	// capabilities this build does not carry refused too (cmd/olivares/wire_noenterprise.go).
	api.RefuseReadsBelow("routine-policies")
	h := newHarnessWith(t, harnessOpts{editionGate: func(method, pattern string) error {
		return api.EditionRouteRefusal(license.EditionCommunity, method, pattern)
	}})
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	hdr := tenantHdr(tenant)

	// The database can contain a policy even when the reader is withheld.
	var id string
	if err := h.st.Mutate(context.Background(), tenant, func(sc store.Scope) error {
		repo, err := sc.Ext("governance.routine_policy")
		if err != nil {
			return err
		}
		rec, err := repo.Create(context.Background(), model.Record{
			"name": "stored-before", "scope_kind": "tenant", "scope_ref": "", "enabled": true,
			"max_cadence_seconds": int64(300), "max_active_routines": int64(4), "require_approval": true,
			"allowed_cron_patterns": `["0 * * * *"]`, "created_by": "user:fixture",
		})
		if err != nil {
			return err
		}
		id = rec.String(model.ColID)
		return nil
	}); err != nil {
		t.Fatalf("store the policy: %v", err)
	}

	readStored := func() model.Record {
		t.Helper()
		var rec model.Record
		err := h.st.View(t.Context(), tenant, func(sc store.Scope) error {
			repo, err := sc.Ext("governance.routine_policy")
			if err != nil {
				return err
			}
			rec, err = repo.Get(t.Context(), model.ID(id))
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return rec
	}
	before := readStored()
	const family = "/v1/m/governance/routine-policies"
	router, ok := h.srv.Handler().(chi.Routes)
	if !ok {
		t.Fatal("cannot enumerate the Community router")
	}
	if err := chi.Walk(router, func(method, path string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if path == family || strings.HasPrefix(path, family+"/") {
			t.Errorf("Community registers %s %s", method, path)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, op := range []struct{ verb, suffix string }{
		{"GET", ""}, {"GET", "/" + id}, {"GET", "/posture"}, {"POST", ""}, {"PUT", "/" + id}, {"DELETE", "/" + id},
	} {
		r := h.do(op.verb, family+op.suffix, admin, map[string]any{"name": "changed", "scope_kind": "tenant"}, hdr)
		e, _ := r.body["error"].(map[string]any)
		if r.code != http.StatusForbidden || len(r.body) != 1 || e["code"] != "edition_required" ||
			e["edition"] != "engineer" || e["capability"] != "routine-policies" || strings.Contains(r.raw, "stored-before") {
			t.Errorf("%s %s: %d %s; want 403 edition_required naming engineer and routine-policies", op.verb, op.suffix, r.code, r.raw)
		}
	}
	if after := readStored(); !reflect.DeepEqual(before, after) {
		t.Fatalf("stored policy changed: before=%v after=%v", before, after)
	}
	if slices.Contains(h.auditActions(tenant), "governance.routine_policy.delete") {
		t.Fatal("refused removal recorded a delete")
	}
}
