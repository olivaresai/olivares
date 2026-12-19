// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package models

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func openModelsTestStore(t *testing.T) (store.Store, model.TenantID, model.TenantID) {
	t.Helper()
	ctx := context.Background()
	st, err := engine.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"}, Register)
	if err != nil {
		t.Fatalf("engine.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	var tenantA, tenantB model.TenantID
	if err := st.System(ctx, func(sys store.SystemScope) error {
		orgA, err := sys.EnsureSystemTenant(ctx)
		if err != nil {
			return err
		}
		tenantA = model.TenantID(orgA.ID)
		orgB, err := sys.CreateOrg(ctx, model.Org{Name: "Tenant B", Slug: "tenant-b", Status: model.StatusActive})
		if err != nil {
			return err
		}
		tenantB = model.TenantID(orgB.ID)
		return nil
	}); err != nil {
		t.Fatalf("provision tenants: %v", err)
	}
	return st, tenantA, tenantB
}

func TestNormalizeEffect(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{in: EffectForbid, want: EffectForbid},
		{in: EffectAllow, want: EffectAllow},
		{in: "", want: EffectAllow},
		{in: "unknown", want: EffectAllow},
		{in: "FORBID", want: EffectAllow},
	}
	for _, tc := range tests {
		if got := normalizeEffect(tc.in); got != tc.want {
			t.Errorf("normalizeEffect(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestRetireUserAccess_DeletesAllowsPreservesForbidsAndAudits(t *testing.T) {
	ctx := context.Background()

	step := RetirementStep(nil)
	if step.Module() != "models" {
		t.Fatalf("Module() = %q, want models", step.Module())
	}
	if _, err := step.RetireUser(ctx, auth.RetirementRequest{}); err == nil {
		t.Fatal("RetireUser with nil handle succeeded, want error")
	}
	covers := RetirementCovers()
	if !slices.Equal(covers, []string{string(ModelAccessKind) + "." + ColMASubjectRef}) {
		t.Fatalf("RetirementCovers() = %v", covers)
	}
	covers[0] = "mutated"
	if RetirementCovers()[0] == "mutated" {
		t.Fatal("RetirementCovers() did not return a defensive copy")
	}

	st, tenantA, tenantB := openModelsTestStore(t)
	user := model.NewID()
	other := model.NewID()

	var allowID, defaultAllowID, forbidID, otherUserID, groupRuleID, tenantBAllowID model.ID
	if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		repo, err := sc.Ext(ModelAccessKind)
		if err != nil {
			return err
		}
		createRule := func(subKind, subRef, targetRef string, effect any) (model.ID, error) {
			rec := model.Record{
				ColMASubjectKind: subKind,
				ColMASubjectRef:  subRef,
				ColMATargetKind:  "model",
				ColMATargetRef:   targetRef,
				ColMAWorkspace:   "default",
			}
			if effect != nil {
				rec[ColMAEffect] = effect
			}
			r, err := repo.Create(ctx, rec)
			if err != nil {
				return "", err
			}
			return model.ID(r.String(model.ColID)), nil
		}

		// Explicit allow -> must be deleted.
		allowID, err = createRule(SubjectUser, user.String(), "model-a", EffectAllow)
		if err != nil {
			return err
		}
		// Null/default effect normalizes to allow -> must be deleted.
		defaultAllowID, err = createRule(SubjectUser, user.String(), "model-b", nil)
		if err != nil {
			return err
		}
		// Explicit forbid -> MUST be preserved so restriction survives re-admission.
		forbidID, err = createRule(SubjectUser, user.String(), "model-c", EffectForbid)
		if err != nil {
			return err
		}
		// Another user's allow -> untouched.
		otherUserID, err = createRule(SubjectUser, other.String(), "model-a", EffectAllow)
		if err != nil {
			return err
		}
		// Non-user subject kind -> untouched.
		groupRuleID, err = createRule("group", "eng", "model-a", EffectAllow)
		return err
	}); err != nil {
		t.Fatalf("seed tenant A model access: %v", err)
	}

	if err := st.Mutate(ctx, tenantB, func(sc store.Scope) error {
		repo, err := sc.Ext(ModelAccessKind)
		if err != nil {
			return err
		}
		r, err := repo.Create(ctx, model.Record{
			ColMASubjectKind: SubjectUser,
			ColMASubjectRef:  user.String(),
			ColMATargetKind:  "model",
			ColMATargetRef:   "model-a",
			ColMAWorkspace:   "default",
			ColMAEffect:      EffectAllow,
		})
		if err != nil {
			return err
		}
		tenantBAllowID = model.ID(r.String(model.ColID))
		return nil
	}); err != nil {
		t.Fatalf("seed tenant B model access: %v", err)
	}

	if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		return retireUserAccess(ctx, sc, user)
	}); err != nil {
		t.Fatalf("retireUserAccess: %v", err)
	}

	if err := st.View(ctx, tenantA, func(sc store.Scope) error {
		repo, err := sc.Ext(ModelAccessKind)
		if err != nil {
			return err
		}
		for _, id := range []model.ID{allowID, defaultAllowID} {
			if _, err := repo.Get(ctx, id); !errors.Is(err, store.ErrNotFound) {
				t.Errorf("retired allow rule %s still exists: %v", id, err)
			}
		}
		for _, id := range []model.ID{forbidID, otherUserID, groupRuleID} {
			if _, err := repo.Get(ctx, id); err != nil {
				t.Errorf("preserved rule %s missing: %v", id, err)
			}
		}

		var retired []model.ID
		if err := sc.Audit().Walk(ctx, 1, func(ev model.AuditEvent) error {
			if ev.Action == string(ModelAccessKind)+".retire" {
				retired = append(retired, ev.TargetID)
			}
			return nil
		}); err != nil {
			return err
		}
		if len(retired) != 2 || !slices.Contains(retired, allowID) || !slices.Contains(retired, defaultAllowID) {
			t.Errorf("audit retired targets = %v, want [%s %s]", retired, allowID, defaultAllowID)
		}
		return nil
	}); err != nil {
		t.Fatalf("verify tenant A retirement: %v", err)
	}

	// Tenant B allow rule for the same user ID must remain untouched.
	if err := st.View(ctx, tenantB, func(sc store.Scope) error {
		repo, err := sc.Ext(ModelAccessKind)
		if err != nil {
			return err
		}
		_, err = repo.Get(ctx, tenantBAllowID)
		return err
	}); err != nil {
		t.Fatalf("tenant B model access rule should remain untouched: %v", err)
	}
}

func TestRegister_AllModelKindsAndUniqueModelGroup(t *testing.T) {
	ctx := context.Background()
	st, tenantA, _ := openModelsTestStore(t)

	allKinds := []model.Kind{
		AvailabilityKind, KeyRefKind, OwnedModelKind, ModelVersionKind,
		InferenceDeploymentKind, FinetuneJobKind, GPAIPostureKind,
		AdmissionPolicyKind, ModelAdmissionKind, DatasetKind, AIBOMKind,
		AgentAIBOMKind, AgentArtifactKind, WorkspaceResidencyKind,
		AccessTierEntitlementKind, ModelGroupKind, ModelAccessKind,
	}
	if err := st.View(ctx, tenantA, func(sc store.Scope) error {
		for _, k := range allKinds {
			if _, err := sc.Ext(k); err != nil {
				t.Errorf("sc.Ext(%s) failed: %v", k, err)
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("verify registered kinds: %v", err)
	}

	// Duplicate model group name within the same tenant must conflict.
	if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		repo, err := sc.Ext(ModelGroupKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(ctx, model.Record{colMGName: "frontier"})
		return err
	}); err != nil {
		t.Fatalf("create first model group: %v", err)
	}
	err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		repo, err := sc.Ext(ModelGroupKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(ctx, model.Record{colMGName: "frontier"})
		return err
	})
	if !errors.Is(err, store.ErrConflict) {
		t.Fatalf("duplicate model group err = %v, want store.ErrConflict", err)
	}
}
