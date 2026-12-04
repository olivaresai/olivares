// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/engine/enginetest"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// withoutRecordOwner is the provider record schema as it was before owner_account_ref.
type withoutRecordOwner struct{ store.ExtensionRegistry }

func (r withoutRecordOwner) Register(d model.EntityDescriptor) error {
	if d.Kind == providerRecordKind {
		fields := make([]model.FieldSpec, 0, len(d.Fields))
		for _, field := range d.Fields {
			if field.Name != colPROwnerAccount {
				fields = append(fields, field)
			}
		}
		d.Fields = fields
	}
	return r.ExtensionRegistry.Register(d)
}

// The record owner is an additive upgrade on both stores: a record written before it
// reads back as nobody's, an owned record keeps its owner, and another tenant reaches
// neither (row-level security on PostgreSQL).
func TestProviderRecordOwnerIsAnAdditiveUpgrade(t *testing.T) {
	for _, kind := range []store.Engine{store.EngineSQLite, store.EnginePostgres} {
		t.Run(string(kind), func(t *testing.T) {
			cfg := store.Config{Engine: kind, DSN: filepath.Join(t.TempDir(), "upgrade.db"), Debug: true}
			if kind == store.EnginePostgres {
				pg := enginetest.IsolatedPostgresSplitOwner(t)
				cfg = store.Config{Engine: kind, DSN: pg.App, OwnerDSN: pg.Owner, AdminDSN: pg.Admin, Debug: true}
			}
			ctx := t.Context()
			m := New()
			old, err := engine.Open(ctx, cfg, func(reg store.ExtensionRegistry) error { return m.RegisterSchema(withoutRecordOwner{reg}) })
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = old.Close() })
			var tenant, other model.TenantID
			if err := old.System(ctx, func(sys store.SystemScope) error {
				if _, err := sys.EnsureSystemTenant(ctx); err != nil {
					return err
				}
				org, err := sys.CreateOrg(ctx, model.Org{Name: "upgrade", Slug: "upgrade", Status: model.StatusActive})
				if err != nil {
					return err
				}
				tenant = org.TenantID
				org, err = sys.CreateOrg(ctx, model.Org{Name: "other", Slug: "other", Status: model.StatusActive})
				other = org.TenantID
				return err
			}); err != nil {
				t.Fatal(err)
			}
			row := func(ref, name string) model.Record {
				return model.Record{
					colPRRef: ref, colPRKind: ProviderKindAnthropic, colPRDisplayName: name,
					colPRSecretRef: "providers/" + ref, colPRState: ProviderRecordActive,
					colPRNameSlot: activeProviderNameSlot(ProviderKindAnthropic, name), colPRProbeState: ProbeNever,
				}
			}
			legacyRef := newProviderRecordRef()
			if err := old.Mutate(ctx, tenant, func(sc store.Scope) error {
				repo, err := sc.Ext(providerRecordKind)
				if err != nil {
					return err
				}
				_, err = repo.Create(ctx, row(legacyRef, "Team key"))
				return err
			}); err != nil {
				t.Fatal(err)
			}
			if err := old.Close(); err != nil {
				t.Fatal(err)
			}

			upgraded, err := engine.Open(ctx, cfg, m.RegisterSchema)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = upgraded.Close() })
			ownedRef := newProviderRecordRef()
			if err := upgraded.Mutate(ctx, tenant, func(sc store.Scope) error {
				repo, err := sc.Ext(providerRecordKind)
				if err != nil {
					return err
				}
				owned := row(ownedRef, "Own key")
				owned[colPROwnerAccount] = "ppf_owner"
				_, err = repo.Create(ctx, owned)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			if err := upgraded.View(ctx, tenant, func(sc store.Scope) error {
				legacy, err := findProviderRecordRec(ctx, sc, legacyRef)
				if err != nil {
					return err
				}
				if !legacy.IsNull(colPROwnerAccount) || providerRecordFromRecord(legacy).OwnerAccountRef != "" {
					t.Fatalf("a record written before owners reads as owned: %v", legacy[colPROwnerAccount])
				}
				owned, err := findProviderRecordRec(ctx, sc, ownedRef)
				if err != nil {
					return err
				}
				if got := providerRecordFromRecord(owned).OwnerAccountRef; got != "ppf_owner" {
					t.Fatalf("owner = %q, want ppf_owner", got)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if err := upgraded.View(ctx, other, func(sc store.Scope) error {
				for _, ref := range []string{legacyRef, ownedRef} {
					if _, err := findProviderRecordRec(ctx, sc, ref); err == nil {
						t.Fatalf("another tenant reads record %s", ref)
					}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}
