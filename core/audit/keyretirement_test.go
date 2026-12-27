// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package audit_test

import (
	"context"
	"crypto/ed25519"
	"testing"

	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// withoutActionIndex is a ledger that can be walked but cannot read one action through an index.
type withoutActionIndex struct {
	store.AuditLog
	store.CanonicalWalker
}

// TestFindKeyRetirements: a key is retired in the ledger that carries its transition and in no
// other, the key that took its place is not, and a key adopted again later stays retired, the
// rule audit verify applies to what it signs. Both ways of reading the ledger agree.
func TestFindKeyRetirements(t *testing.T) {
	ctx := context.Background()
	kms := newMockKMS(t)
	keyA, keyB := newSigningKey(t), newSigningKey(t)
	signer, err := audit.NewSigner(keyA, audit.WithCheckpointKey(kms))
	if err != nil {
		t.Fatal(err)
	}
	st := signedStore(t, signer)
	tenant, other := provisionTenant(t, st), provisionTenant(t, st)
	appendEvents(t, st, tenant, 3) // the tail is entry 4

	offBox := audit.NewCheckpointVerifier()
	if err := offBox.AddCheckpointKey(ctx, kms); err != nil {
		t.Fatal(err)
	}
	find := func(tenant model.TenantID, key ed25519.PrivateKey) []audit.KeyRetirement {
		t.Helper()
		var indexed, walked []audit.KeyRetirement
		if err := st.View(ctx, tenant, func(sc store.Scope) error {
			var err error
			if indexed, err = audit.FindKeyRetirements(ctx, sc.Audit(), publicOf(key)); err != nil {
				return err
			}
			walked, err = audit.FindKeyRetirements(ctx, withoutActionIndex{sc.Audit(), sc.Audit().(store.CanonicalWalker)}, publicOf(key))
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if len(indexed) != len(walked) {
			t.Fatalf("the index finds %d transitions and the full walk %d", len(indexed), len(walked))
		}
		for i := range indexed {
			if indexed[i].KeyRotationEvidence != walked[i].KeyRotationEvidence || indexed[i].MarkerSeq != walked[i].MarkerSeq {
				t.Fatalf("the index reads %+v and the full walk %+v", indexed[i], walked[i])
			}
		}
		return indexed
	}

	if got := find(tenant, keyA); len(got) != 0 {
		t.Fatalf("retired before any transition: %+v", got)
	}
	recordTransition(t, st, tenant, signer, keyA, keyB)

	got := find(tenant, keyA)
	if len(got) != 1 {
		t.Fatalf("transitions that retire the old key = %+v, want one", got)
	}
	r := got[0]
	if r.MarkerSeq != 5 || r.PriorLastSeq != 4 || r.Tenant != tenant.String() ||
		r.PriorFingerprint != audit.KeyFingerprint(publicOf(keyA)) || r.NewFingerprint != audit.KeyFingerprint(publicOf(keyB)) {
		t.Fatalf("retirement = %+v, want entry 5 closing the old key at entry 4", r)
	}
	if !r.SignedBy(offBox) {
		t.Fatal("the off-box key does not verify the transition it signed")
	}
	if r.SignedBy(nil) || r.SignedBy(audit.NewCheckpointVerifier().AddEd25519(publicOf(keyA))) {
		t.Fatal("a transition verifies without the off-box key that signed it")
	}
	if got := find(tenant, keyB); len(got) != 0 {
		t.Fatalf("the key that took its place is retired: %+v", got)
	}
	if got := find(other, keyA); len(got) != 0 {
		t.Fatalf("one organization's transition retires the key in another's ledger: %+v", got)
	}

	recordTransition(t, st, tenant, signer, keyB, keyA)
	if got := find(tenant, keyA); len(got) != 1 {
		t.Fatalf("a key adopted again after its retirement = %+v, want it still retired", got)
	}
}

// TestAPlantedTransitionDoesNotVerify: somebody who can write the ledger but not use the
// off-box key plants a transition that names it. It is found, and its signature gives it away.
func TestAPlantedTransitionDoesNotVerify(t *testing.T) {
	ctx := context.Background()
	kms, thief := newMockKMS(t), newMockKMS(t) // two keys, one name
	keyA, keyB := newSigningKey(t), newSigningKey(t)
	planter, err := audit.NewSigner(keyA, audit.WithCheckpointKey(thief))
	if err != nil {
		t.Fatal(err)
	}
	st := signedStore(t, planter)
	tenant := provisionTenant(t, st)
	recordTransition(t, st, tenant, planter, keyA, keyB)

	offBox := audit.NewCheckpointVerifier()
	if err := offBox.AddCheckpointKey(ctx, kms); err != nil {
		t.Fatal(err)
	}
	if err := st.View(ctx, tenant, func(sc store.Scope) error {
		found, err := audit.FindKeyRetirements(ctx, sc.Audit(), publicOf(keyA))
		if err != nil {
			return err
		}
		if len(found) != 1 || found[0].OffBoxKeyID != kms.KeyID() || found[0].SignedBy(offBox) {
			t.Fatalf("planted transition = %+v, want one that names the off-box key and that it did not sign", found)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func newSigningKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return priv
}

func publicOf(priv ed25519.PrivateKey) ed25519.PublicKey { return priv.Public().(ed25519.PublicKey) }

// recordTransition records that prior signs nothing after the current tail of tenant's ledger
// and that next takes its place, as `olivares audit key-transition` does.
func recordTransition(t *testing.T, st store.Store, tenant model.TenantID, signer *audit.Signer, prior, next ed25519.PrivateKey) {
	t.Helper()
	ctx := context.Background()
	tail := headOf(t, st, tenant)
	if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
		_, _, err := audit.RecordKeyRotation(ctx, sc.Audit(), signer, audit.KeyRotationEvidence{
			Tenant:           tenant.String(),
			PriorFingerprint: audit.KeyFingerprint(publicOf(prior)),
			PriorLastSeq:     tail,
			NewFingerprint:   audit.KeyFingerprint(publicOf(next)),
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
}
