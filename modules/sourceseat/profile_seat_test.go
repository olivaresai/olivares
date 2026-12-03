// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sourceseat_test

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sourceseat"
)

func openTestStore(t *testing.T, withBindings bool) (store.Store, model.TenantID) {
	t.Helper()
	var reg func(store.ExtensionRegistry) error
	if withBindings {
		reg = func(r store.ExtensionRegistry) error {
			return r.Register(model.EntityDescriptor{
				Kind:  "sourcescope.binding",
				Table: "sourcescope_binding",
				Fields: []model.FieldSpec{
					{Name: "source_type", Kind: model.KindText, Indexed: true, Principal: model.None("test fixture")},
					{Name: "source_ref", Kind: model.KindText, Indexed: true, Principal: model.None("test fixture")},
					{Name: "scope_tree", Kind: model.KindText, Principal: model.None("test fixture")},
					{Name: "scope_ref", Kind: model.KindText, Principal: model.None("test fixture")},
					{Name: "enabled", Kind: model.KindBool},
					{Name: "created_by", Kind: model.KindText, Principal: model.None("test fixture")},
					{Name: "effect", Kind: model.KindText, Nullable: true, Principal: model.None("test fixture")},
				},
			})
		}
	}
	st, err := engine.Open(t.Context(), store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true}, reg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	var tenant model.TenantID
	if err := st.System(t.Context(), func(sys store.SystemScope) error {
		if _, err := sys.EnsureSystemTenant(t.Context()); err != nil {
			return err
		}
		created, err := sys.CreateOrg(t.Context(), model.Org{Name: "Acme", Slug: "acme", Status: model.StatusActive})
		if err != nil {
			return err
		}
		tenant = created.TenantID
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return st, tenant
}

func seedBinding(t *testing.T, st store.Store, tenant model.TenantID, ref, tree, scopeRef, effect string, enabled bool) {
	t.Helper()
	if err := st.Mutate(t.Context(), tenant, func(sc store.Scope) error {
		repo, err := sc.Ext("sourcescope.binding")
		if err != nil {
			return err
		}
		_, err = repo.Create(t.Context(), model.Record{
			"source_type": "profile", "source_ref": ref,
			"scope_tree": tree, "scope_ref": scopeRef,
			"enabled": enabled, "created_by": "seed", "effect": effect,
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func enabledBindings(t *testing.T, st store.Store, tenant model.TenantID, ref string) []string {
	t.Helper()
	var out []string
	if err := st.View(t.Context(), tenant, func(sc store.Scope) error {
		repo, err := sc.Ext("sourcescope.binding")
		if err != nil {
			return err
		}
		rows, _, err := repo.List(t.Context(), model.Query{
			Filters: []model.Filter{{Column: "source_type", Op: model.OpEq, Value: "profile"}, {Column: "source_ref", Op: model.OpEq, Value: ref}},
			Limit:   50,
		})
		for _, r := range rows {
			if r.Bool("enabled") {
				out = append(out, r.String("effect")+":"+r.String("scope_tree")+":"+r.String("scope_ref"))
			}
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

func seatAuditMetas(t *testing.T, st store.Store, tenant model.TenantID, ref string) []map[string]any {
	t.Helper()
	var out []map[string]any
	if err := st.View(t.Context(), tenant, func(sc store.Scope) error {
		walker, ok := sc.Audit().(store.CanonicalWalker)
		if !ok {
			t.Fatal("canonical audit walker unavailable")
		}
		return walker.WalkCanonical(t.Context(), 0, func(ev model.AuditEvent, meta string, _ []byte) error {
			if ev.Action != "sourcescope.binding.seat_retired" {
				return nil
			}
			m := map[string]any{}
			if err := json.Unmarshal([]byte(meta), &m); err != nil {
				return err
			}
			if m["source_ref"] == ref {
				out = append(out, m)
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestRetireSeatSharingWithoutBindingsTableDoesNothing(t *testing.T) {
	st, tenant := openTestStore(t, false)
	if err := st.View(t.Context(), tenant, func(sc store.Scope) error {
		retired, err := sourceseat.RetireSeatSharing(t.Context(), sc, "ppf_seat", "ana", false)
		if err != nil || len(retired) != 0 {
			t.Fatalf("RetireSeatSharing without bindings table = (%v, %v), want (nil, nil)", retired, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestRetireSeatSharingKeepsAnOwnedSeatWithItsOwnerAndLeavesForbids(t *testing.T) {
	st, tenant := openTestStore(t, true)
	const ref = "ppf_owned"
	seedBinding(t, st, tenant, ref, "user", "ana", "allow", true)
	seedBinding(t, st, tenant, ref, "user_group", "sales", "allow", true)
	seedBinding(t, st, tenant, ref, "workspace", "eng", "allow", true)
	seedBinding(t, st, tenant, ref, "user_group", "contractors", "forbid", true)
	seedBinding(t, st, tenant, ref, "user", "luis", "allow", false)

	var preview []sourceseat.SeatSubject
	if err := st.View(t.Context(), tenant, func(sc store.Scope) error {
		var err error
		preview, err = sourceseat.RetireSeatSharing(t.Context(), sc, ref, "ana", false)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	wantSubjects := []sourceseat.SeatSubject{{ScopeTree: "user_group", ScopeRef: "sales"}, {ScopeTree: "workspace", ScopeRef: "eng"}}
	if !slices.Equal(preview, wantSubjects) {
		t.Fatalf("dry-run subjects = %v, want %v", preview, wantSubjects)
	}
	if got := len(enabledBindings(t, st, tenant, ref)); got != 4 {
		t.Fatalf("dry-run changed enabled bindings to %d, want 4 untouched", got)
	}

	var applied []sourceseat.SeatSubject
	if err := st.Mutate(t.Context(), tenant, func(sc store.Scope) error {
		var err error
		applied, err = sourceseat.RetireSeatSharing(t.Context(), sc, ref, "ana", true)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(applied, wantSubjects) {
		t.Fatalf("applied subjects = %v, want %v", applied, wantSubjects)
	}
	wantEnabled := []string{"allow:user:ana", "forbid:user_group:contractors"}
	if got := enabledBindings(t, st, tenant, ref); !slices.Equal(got, wantEnabled) {
		t.Fatalf("enabled after retirement = %v, want %v", got, wantEnabled)
	}
	metas := seatAuditMetas(t, st, tenant, ref)
	if len(metas) != 2 {
		t.Fatalf("audit entries = %d, want 2: %v", len(metas), metas)
	}
	for _, m := range metas {
		if _, ok := m["posture_relaxed"]; ok {
			t.Errorf("audit entry records posture_relaxed while Ana's allow still confines the profile: %v", m)
		}
	}

	// Running again on the converged rows writes nothing.
	if err := st.Mutate(t.Context(), tenant, func(sc store.Scope) error {
		again, err := sourceseat.RetireSeatSharing(t.Context(), sc, ref, "ana", true)
		if err != nil || len(again) != 0 {
			t.Fatalf("second RetireSeatSharing = (%v, %v), want empty", again, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestRetireSeatSharingKeepsALonePersonOrRecordsRelaxingTheLastAllow(t *testing.T) {
	st, tenant := openTestStore(t, true)
	const single, shared = "ppf_single", "ppf_shared"
	seedBinding(t, st, tenant, single, "user", "luis", "allow", true)
	seedBinding(t, st, tenant, shared, "user_group", "sales", "allow", true)
	seedBinding(t, st, tenant, shared, "user", "luis", "allow", true)

	if err := st.Mutate(t.Context(), tenant, func(sc store.Scope) error {
		if got, err := sourceseat.RetireSeatSharing(t.Context(), sc, single, "", true); err != nil || len(got) != 0 {
			t.Fatalf("lone person seat retired (%v, %v), want none", got, err)
		}
		got, err := sourceseat.RetireSeatSharing(t.Context(), sc, shared, "", true)
		if err != nil || len(got) != 2 {
			t.Fatalf("shared unowned seat retired (%v, %v), want 2 subjects", got, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := enabledBindings(t, st, tenant, single); !slices.Equal(got, []string{"allow:user:luis"}) {
		t.Fatalf("lone person seat enabled = %v, want [allow:user:luis]", got)
	}
	if got := enabledBindings(t, st, tenant, shared); len(got) != 0 {
		t.Fatalf("shared unowned seat enabled = %v, want none", got)
	}
	metas := seatAuditMetas(t, st, tenant, shared)
	if len(metas) != 2 {
		t.Fatalf("shared seat audit entries = %d, want 2", len(metas))
	}
	if _, relaxed := metas[0]["posture_relaxed"]; relaxed {
		t.Errorf("first disabled allow recorded posture_relaxed while a second allow remained: %v", metas[0])
	}
	if metas[1]["posture_relaxed"] != "last allow disabled (the source becomes global)" {
		t.Errorf("last disabled allow posture_relaxed = %v, want last allow disabled reason", metas[1]["posture_relaxed"])
	}
}
