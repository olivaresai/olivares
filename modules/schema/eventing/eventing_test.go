// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package eventing

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func openEventingTestStore(t *testing.T) (store.Store, model.TenantID, model.TenantID) {
	t.Helper()
	ctx := context.Background()
	st, err := engine.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"}, Register)
	if err != nil {
		t.Fatalf("engine.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	var tenantA, tenantB model.TenantID
	if err := st.System(ctx, func(sys store.SystemScope) error {
		if _, err := sys.EnsureSystemTenant(ctx); err != nil {
			return err
		}
		orgA, err := sys.CreateOrg(ctx, model.Org{Name: "Tenant A", Slug: "tenant-a", Status: model.StatusActive})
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

func egressFenceGeneration(t *testing.T, st store.Store) int64 {
	t.Helper()
	rs, ok := st.(store.RolloutStater)
	if !ok {
		t.Fatalf("store %T does not implement store.RolloutStater", st)
	}
	state, err := rs.RolloutState(context.Background(), EgressWriterFenceControlKey)
	if err != nil {
		t.Fatalf("RolloutState(%q): %v", EgressWriterFenceControlKey, err)
	}
	return state.Generation
}

func stampWriterAttestation(ctx context.Context, sc store.Scope, generation int64, rec model.Record) error {
	attest, err := sc.Ext(WriterAttestKind)
	if err != nil {
		return err
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return err
	}
	nonce := hex.EncodeToString(raw)
	if _, err := attest.Create(ctx, model.Record{
		ColAttestNonce:      nonce,
		ColAttestCapability: int64(1),
		ColAttestGeneration: generation,
	}); err != nil {
		return err
	}
	rec[ColWriterNonce] = nonce
	return nil
}

func TestEgressCompatProjectionsAndRolloutControls(t *testing.T) {
	projs := EgressCompatProjections()
	if len(projs) != 2 {
		t.Fatalf("EgressCompatProjections() len = %d, want 2", len(projs))
	}
	if projs[0].Kind != EgressSeedKind || !projs[0].AppendOnly {
		t.Errorf("projs[0] = (%s, appendOnly=%v), want (%s, true)", projs[0].Kind, projs[0].AppendOnly, EgressSeedKind)
	}
	if projs[1].Kind != EgressExceptionKind || !projs[1].AppendOnly {
		t.Errorf("projs[1] = (%s, appendOnly=%v), want (%s, true)", projs[1].Kind, projs[1].AppendOnly, EgressExceptionKind)
	}
	for _, d := range projs {
		if defects := d.PrincipalDefects(); len(defects) != 0 {
			t.Errorf("projection %s has principal defects: %v", d.Kind, defects)
		}
	}

	controls := []struct {
		name    string
		control store.RolloutControl
		wantKey string
	}{
		{name: "egress destination rollout", control: egressRolloutControl(), wantKey: EgressRolloutControlKey},
		{name: "egress writer fence rollout", control: egressWriterFenceControl(), wantKey: EgressWriterFenceControlKey},
	}
	for _, tc := range controls {
		t.Run(tc.name, func(t *testing.T) {
			if tc.control.Key != tc.wantKey {
				t.Errorf("Key = %q, want %q", tc.control.Key, tc.wantKey)
			}
			if tc.control.WitnessTable != SubscriptionTable {
				t.Errorf("WitnessTable = %q, want %q", tc.control.WitnessTable, SubscriptionTable)
			}
			if tc.control.LegacyMode != store.RolloutLegacyCompat || tc.control.FreshMode != store.RolloutEnforced {
				t.Errorf("modes = (%v, %v), want (%v, %v)",
					tc.control.LegacyMode, tc.control.FreshMode,
					store.RolloutLegacyCompat, store.RolloutEnforced)
			}
		})
	}
}

func TestRegister_EntitiesAppendOnlyAndUniqueness(t *testing.T) {
	ctx := context.Background()
	st, tenantA, tenantB := openEventingTestStore(t)

	allKinds := []model.Kind{
		RevisionKind, SubscriptionKind, EventKind, DeliveryKind, CursorKind,
		SubscriptionSinkKind, EgressExceptionKind, EgressSeedKind, WriterAttestKind,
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

	subRec := func(name, owner string) model.Record {
		return model.Record{
			ColSubName:        name,
			ColSubEnabled:     true,
			ColSubTypes:       `["agent.created"]`,
			ColSubEndpoint:    "https://hooks.example.com/events",
			ColSubSecret:      "sealed-secret",
			ColSubSecretHint:  "abcd",
			ColSubRole:        "viewer",
			ColSubOwnerActor:  owner,
			ColSubOwnerActorK: model.ActorUser,
		}
	}

	// Subscription name is unique per tenant, allowed across different tenants.
	owner := "user:" + model.NewID().String()
	fenceGen := egressFenceGeneration(t, st)

	// Fresh stores enforce the egress writer fence: an unattested write is refused.
	unattestedErr := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		repo, err := sc.Ext(SubscriptionKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(ctx, subRec("alerts-unattested", owner))
		return err
	})
	if unattestedErr == nil || !strings.Contains(unattestedErr.Error(), "eventing egress writer fence") {
		t.Fatalf("unattested subscription create err = %v, want writer fence refusal", unattestedErr)
	}

	if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		repo, err := sc.Ext(SubscriptionKind)
		if err != nil {
			return err
		}
		rec := subRec("alerts", owner)
		if err := stampWriterAttestation(ctx, sc, fenceGen, rec); err != nil {
			return err
		}
		_, err = repo.Create(ctx, rec)
		return err
	}); err != nil {
		t.Fatalf("create subscription in tenant A: %v", err)
	}

	err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		repo, err := sc.Ext(SubscriptionKind)
		if err != nil {
			return err
		}
		rec := subRec("alerts", owner)
		if err := stampWriterAttestation(ctx, sc, fenceGen, rec); err != nil {
			return err
		}
		_, err = repo.Create(ctx, rec)
		return err
	})
	if !errors.Is(err, store.ErrConflict) {
		t.Fatalf("duplicate subscription name in tenant A err = %v, want store.ErrConflict", err)
	}

	if err := st.Mutate(ctx, tenantB, func(sc store.Scope) error {
		repo, err := sc.Ext(SubscriptionKind)
		if err != nil {
			return err
		}
		rec := subRec("alerts", owner)
		if err := stampWriterAttestation(ctx, sc, fenceGen, rec); err != nil {
			return err
		}
		_, err = repo.Create(ctx, rec)
		return err
	}); err != nil {
		t.Fatalf("same subscription name in tenant B should succeed: %v", err)
	}

	// RevisionKind is AppendOnly: creating works, deleting is refused.
	var revID model.ID
	if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		revs, err := sc.Ext(RevisionKind)
		if err != nil {
			return err
		}
		r, err := revs.Create(ctx, model.Record{
			ColRevSubject:  model.NewID().String(),
			ColRevOp:       "create",
			ColRevSnapshot: `{"name":"alerts"}`,
			ColRevActor:    owner,
			ColRevActorK:   model.ActorUser,
		})
		if err != nil {
			return err
		}
		revID = model.ID(r.String(model.ColID))
		return nil
	}); err != nil {
		t.Fatalf("create revision: %v", err)
	}

	err = st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		revs, err := sc.Ext(RevisionKind)
		if err != nil {
			return err
		}
		return revs.Delete(ctx, revID)
	})
	if !errors.Is(err, store.ErrAppendOnly) {
		t.Fatalf("deleting append-only revision err = %v, want store.ErrAppendOnly", err)
	}
}

func TestRetirementStep_OwnerAndTokenCredentialMatching(t *testing.T) {
	ctx := context.Background()

	step := RetirementStep(nil)
	if step.Module() != "eventing" {
		t.Fatalf("Module() = %q, want eventing", step.Module())
	}
	if _, err := step.RetireUser(ctx, auth.RetirementRequest{}); err == nil {
		t.Fatal("RetireUser with nil handle succeeded, want error")
	}
	covers := RetirementCovers()
	if !slices.Equal(covers, []string{string(SubscriptionKind) + "." + ColSubOwnerActor}) {
		t.Fatalf("RetirementCovers() = %v", covers)
	}
	covers[0] = "mutated"
	if RetirementCovers()[0] == "mutated" {
		t.Fatal("RetirementCovers() did not return a defensive copy")
	}

	st, tenantA, _ := openEventingTestStore(t)
	fenceGen := egressFenceGeneration(t, st)
	user := model.NewID()
	cred := model.NewID()
	other := model.NewID()

	var userSubID, tokenSubID model.ID
	if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		repo, err := sc.Ext(SubscriptionKind)
		if err != nil {
			return err
		}
		create := func(name, actor, kind string) (model.ID, error) {
			rec := model.Record{
				ColSubName:        name,
				ColSubEnabled:     true,
				ColSubTypes:       `["agent.created"]`,
				ColSubEndpoint:    "https://hooks.example.com/" + name,
				ColSubSecret:      "sealed",
				ColSubSecretHint:  "hint",
				ColSubRole:        "viewer",
				ColSubOwnerActor:  actor,
				ColSubOwnerActorK: kind,
			}
			if err := stampWriterAttestation(ctx, sc, fenceGen, rec); err != nil {
				return "", err
			}
			r, err := repo.Create(ctx, rec)
			if err != nil {
				return "", err
			}
			return model.ID(r.String(model.ColID)), nil
		}
		userSubID, err = create("sub-user", "user:"+user.String(), model.ActorUser)
		if err != nil {
			return err
		}
		tokenSubID, err = create("sub-token", "token:"+cred.String(), "token")
		if err != nil {
			return err
		}
		_, err = create("sub-other", "user:"+other.String(), model.ActorUser)
		return err
	}); err != nil {
		t.Fatalf("seed subscriptions: %v", err)
	}

	req := auth.RetirementRequest{Tenant: tenantA, User: user, Credentials: []model.ID{cred}}
	if err := st.View(ctx, tenantA, func(sc store.Scope) error {
		repo, err := sc.Ext(SubscriptionKind)
		if err != nil {
			return err
		}
		owned, unk, err := auth.RowsNamingAccount(ctx, repo, PdeclSubscriptionOwner, ColSubOwnerActor, req)
		if err != nil {
			return err
		}
		if unk {
			t.Errorf("RowsNamingAccount reported unknown kind unexpectedly")
		}
		var got []model.ID
		for _, rec := range owned {
			got = append(got, model.ID(rec.String(model.ColID)))
		}
		want := []model.ID{userSubID, tokenSubID}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("owned subscriptions = %v, want %v", got, want)
		}
		return nil
	}); err != nil {
		t.Fatalf("verify subscription ownership matching: %v", err)
	}
}
