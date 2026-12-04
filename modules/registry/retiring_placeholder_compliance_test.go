// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package registry

import (
	"context"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/modulespec"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/schema"
	complianceschema "github.com/olivaresai/olivares/modules/schema/compliance"
)

// The Community build withholds the compliance module, and removing a person from a tenant
// is every edition's (EDITIONS.md I1): the compliance placeholder carries the module's
// retirement step over its stored legal holds, so the census the Community composition
// declares compliance to stays ready, and a hold a Business engine stored that names the
// account blocks the retirement until the hold is released, as it does with the module.
func TestTheCompliancePlaceholderRetiresAnAccountOverTheStoredHolds(t *testing.T) {
	ctx := context.Background()
	var spec modulespec.Spec
	for _, s := range modulespec.All() {
		if s.Namespace == "compliance" {
			spec = s
		}
	}
	if spec.RetirementOrder == 0 {
		t.Fatal("the compliance row is not a retirement module")
	}
	if _, ok := schema.RetirementFor(spec.Namespace); !ok {
		t.Fatal("modules/schema holds no compliance retirement")
	}
	p, ok := placeholderFor(spec).(*retiringPlaceholder)
	if !ok {
		t.Fatalf("the compliance placeholder is %T, want a retiring placeholder", placeholderFor(spec))
	}
	if covers := p.RetirementCovers(); len(covers) == 0 || !slices.Equal(covers, complianceschema.RetirementCovers()) {
		t.Fatalf("the placeholder covers %v, want the module's counted columns %v", covers, complianceschema.RetirementCovers())
	}
	step := p.RetirementStep()
	if step.Module() != "compliance" {
		t.Fatalf("the step is declared as %q, want compliance", step.Module())
	}

	st, err := engine.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"}, p.RegisterSchema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	var tenant model.TenantID
	if err := st.System(ctx, func(sc store.SystemScope) error {
		if _, e := sc.EnsureSystemTenant(ctx); e != nil {
			return e
		}
		org, e := sc.CreateOrg(ctx, model.Org{Name: "holds", Slug: "holds", Status: model.StatusActive})
		tenant = org.TenantID
		return e
	}); err != nil {
		t.Fatal(err)
	}
	req := auth.RetirementRequest{Tenant: tenant, Generation: 1}
	if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
		u, err := as.Users().Create(ctx, model.User{Email: "held-person@placeholder.test", DisplayName: "Held person", Status: model.StatusActive})
		req.User = u.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.AuthView(ctx, func(as store.AuthScope) error {
		reader, ok := as.(store.AuthUserAuthorityEvidenceScope)
		if !ok {
			t.Fatal("the store exposes no user authority evidence")
		}
		fact, err := reader.ReadUserAuthorityFact(ctx, req.User)
		req.UserAuthority = fact.Version
		return err
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := step.RetireUser(ctx, req); err == nil {
		t.Fatal("a placeholder given no data handle retired an account")
	}
	p.UseData(api.NewModuleData(st))
	if out, err := step.RetireUser(ctx, req); err != nil || len(out.Blocking) != 0 {
		t.Fatalf("retirement with no stored hold = %+v, %v; want clean", out, err)
	}

	// A hold naming the account, as a Business engine stored it.
	var hold model.ID
	if err := auth.FencedWrite(ctx, auth.NewAuthenticator(st, nil), tenant, []model.ID{req.User}, auth.FenceDirectory,
		func(fn func(store.Scope) error) error { return st.Mutate(ctx, tenant, fn) },
		func(sc store.Scope, _ bool) error {
			repo, err := sc.Ext(complianceschema.LegalHoldKind)
			if err != nil {
				return err
			}
			row, err := repo.Create(ctx, model.Record{
				"matter_ref": "matter-placeholder", "scope_kind": "subject", "subject_kind": "user",
				"subject_ref": req.User.String(), "reason": "stored by a Business engine", "status": "active", "created_by": "test",
			})
			if err == nil {
				hold = model.ID(row.String(model.ColID))
			}
			return err
		}); err != nil {
		t.Fatalf("store the hold: %v", err)
	}
	out, err := step.RetireUser(ctx, req)
	if want := []string{string(complianceschema.LegalHoldKind) + ":" + hold.String()}; err != nil || !slices.Equal(out.Blocking, want) {
		t.Fatalf("retirement under a stored hold = %+v, %v; want blocked by %v", out, err, want)
	}

	// The hold is released, as an approved release of a Business engine leaves it: the
	// store passes that update of the hold and no other (modules/schema/compliance
	// disposition.go). The retirement then completes.
	if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(complianceschema.LegalHoldKind)
		if err != nil {
			return err
		}
		rec, err := repo.Get(ctx, hold)
		if err != nil {
			return err
		}
		approved := complianceschema.WithHoldRelease(ctx, complianceschema.HoldRelease{
			Tenant: tenant, ID: hold, Version: rec.Int(model.ColVersion), Plan: complianceschema.HoldPlanHash(rec),
		})
		rec["status"] = "released"
		_, err = repo.Update(approved, rec)
		return err
	}); err != nil {
		t.Fatalf("release the hold: %v", err)
	}
	if out, err := step.RetireUser(ctx, req); err != nil || len(out.Blocking) != 0 {
		t.Fatalf("retirement after the hold was released = %+v, %v; want clean", out, err)
	}
}
