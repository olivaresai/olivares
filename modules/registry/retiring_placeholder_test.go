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
	orchestrationschema "github.com/olivaresai/olivares/modules/schema/orchestration"
)

// The placeholder of a module whose rows an account's retirement must account for carries
// that module's retirement step over its own tables (modules/schema): the Community
// composition declares the module to the erasure census, and the census is ready only when
// every declared module has a step. Without the data handle every module is given, the step
// fails closed; with it, an account that owns a stored schedule is blocked from retiring
// until the tenant removes the schedule, and then its retirement completes.
func TestARetiringPlaceholderRetiresAnAccountFromTheModuleTables(t *testing.T) {
	ctx := context.Background()
	var spec modulespec.Spec
	for _, s := range modulespec.All() {
		if s.Namespace == "orchestration" {
			spec = s
		}
	}
	if spec.RetirementOrder == 0 {
		t.Fatal("the orchestration row is not a retirement module")
	}
	if _, ok := schema.RetirementFor(spec.Namespace); !ok {
		t.Fatal("modules/schema holds no orchestration retirement")
	}
	p, ok := placeholderFor(spec).(*retiringPlaceholder)
	if !ok {
		t.Fatalf("the orchestration placeholder is %T, want a retiring placeholder", placeholderFor(spec))
	}
	if covers := p.RetirementCovers(); len(covers) == 0 || !slices.Equal(covers, orchestrationschema.RetirementCovers()) {
		t.Fatalf("the placeholder covers %v, want the module's counted columns %v", covers, orchestrationschema.RetirementCovers())
	}
	step := p.RetirementStep()
	if step.Module() != "orchestration" {
		t.Fatalf("the step is declared as %q, want orchestration", step.Module())
	}

	st, err := engine.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"}, p.RegisterSchema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	// An organization's tenant, which carries the authorization generation a retirement
	// reads (core/store authorization_epoch.go); the system tenant has none.
	var tenant model.TenantID
	if err := st.System(ctx, func(sc store.SystemScope) error {
		if _, e := sc.EnsureSystemTenant(ctx); e != nil {
			return e
		}
		org, e := sc.CreateOrg(ctx, model.Org{Name: "placeholder", Slug: "placeholder", Status: model.StatusActive})
		tenant = org.TenantID
		return e
	}); err != nil {
		t.Fatal(err)
	}
	req := auth.RetirementRequest{Tenant: tenant, Generation: 1}
	if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
		u, err := as.Users().Create(ctx, model.User{Email: "retiring-owner@placeholder.test", DisplayName: "Retiring owner", Status: model.StatusActive})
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
	if out, err := step.RetireUser(ctx, req); err != nil || len(out.Blocking) != 0 || len(out.UnknownKinds) != 0 {
		t.Fatalf("retirement with no orchestration row = %+v, %v; want clean", out, err)
	}

	// A schedule the account owns, as an earlier Business build stored it.
	var schedule model.ID
	if err := auth.FencedWrite(ctx, auth.NewAuthenticator(st, nil), tenant, []model.ID{req.User}, auth.FenceDirectory,
		func(fn func(store.Scope) error) error { return st.Mutate(ctx, tenant, fn) },
		func(sc store.Scope, _ bool) error {
			repo, err := sc.Ext(orchestrationschema.ScheduleKind)
			if err != nil {
				return err
			}
			row, err := repo.Create(ctx, model.Record{
				"name": "nightly-review", "subject_kind": "agent", "subject_ref": "agent-nightly", "trigger_kind": "cron",
				"expected_interval_seconds": int64(86400), "grace_factor": int64(2), "desired_status": "active",
				"owner_actor": "user:" + req.User.String(), "owner_actor_kind": "user", "owner_user_ref": req.User.String(),
			})
			if err == nil {
				schedule = model.ID(row.String(model.ColID))
			}
			return err
		}); err != nil {
		t.Fatalf("store the owned schedule: %v", err)
	}
	out, err := step.RetireUser(ctx, req)
	if want := []string{string(orchestrationschema.ScheduleKind) + ":" + schedule.String()}; err != nil || !slices.Equal(out.Blocking, want) {
		t.Fatalf("retirement with an owned schedule = %+v, %v; want blocked by %v", out, err, want)
	}

	// The tenant removes the schedule: the retirement completes.
	if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(orchestrationschema.ScheduleKind)
		if err != nil {
			return err
		}
		return repo.Delete(ctx, schedule)
	}); err != nil {
		t.Fatalf("remove the schedule: %v", err)
	}
	if out, err := step.RetireUser(ctx, req); err != nil || len(out.Blocking) != 0 {
		t.Fatalf("retirement after the schedule was removed = %+v, %v; want clean", out, err)
	}
}
