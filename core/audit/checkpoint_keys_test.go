// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package audit_test

import (
	"context"
	"crypto/ed25519"
	"errors"
	"testing"

	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/store"
)

// onBoxKey is an on-box signing key: the one in use, or one a rotation retired.
func onBoxKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return priv
}

// TestCheckpointVerifierCoversEveryKeyOfTheInstallation: the checkpoints of the on-box key a
// rotation retired, of the one in use and of the off-box key verify as one ledger. One signed
// by anybody else still fails.
func TestCheckpointVerifierCoversEveryKeyOfTheInstallation(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	tenant := provisionTenant(t, st)
	signer := func(key ed25519.PrivateKey, opts ...audit.Option) *audit.Signer {
		t.Helper()
		s, err := audit.NewSigner(key, opts...)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	retired, inUse := onBoxKey(t), onBoxKey(t)
	installation := signer(inUse,
		audit.WithPriorKeys(retired.Public().(ed25519.PublicKey)), audit.WithCheckpointKey(newMockKMS(t)))

	checkpoint := func(by *audit.Signer) {
		t.Helper()
		appendEvents(t, st, tenant, 1)
		if _, ok, err := by.Checkpoint(ctx, st, tenant); err != nil || !ok {
			t.Fatalf("checkpoint = (%v, %v)", ok, err)
		}
	}
	verify := func() (rep audit.CheckpointReport) {
		t.Helper()
		keys, err := installation.CheckpointVerifier(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.View(ctx, tenant, func(sc store.Scope) error {
			var err error
			rep, err = audit.VerifyCheckpointsWith(ctx, sc.Audit(), keys)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return rep
	}

	checkpoint(signer(retired))
	checkpoint(signer(inUse))
	checkpoint(installation)
	if rep := verify(); !rep.OK || rep.Checkpoints != 3 {
		t.Fatalf("three checkpoints of this installation = %+v, want all verified", rep)
	}
	checkpoint(signer(onBoxKey(t)))
	if rep := verify(); rep.Status() != audit.CheckpointStatusFailed || rep.Reason != "checkpoint-sig-invalid" {
		t.Fatalf("a checkpoint signed by a stranger = %+v, want it failed", rep)
	}
}

// TestAnUnreadableCheckpointKeyIsNotAVerdict: when the key service does not give the public
// half, the error says so and keeps the cause.
func TestAnUnreadableCheckpointKeyIsNotAVerdict(t *testing.T) {
	refused := errors.New("not authorized to read the public key")
	signer, err := audit.NewSigner(onBoxKey(t), audit.WithCheckpointKey(unreadableKMS{newMockKMS(t), refused}))
	if err != nil {
		t.Fatal(err)
	}
	keys, err := signer.CheckpointVerifier(context.Background())
	if keys != nil || !errors.Is(err, audit.ErrCheckpointKeyUnavailable) || !errors.Is(err, refused) {
		t.Fatalf("CheckpointVerifier = (%v, %v), want ErrCheckpointKeyUnavailable with its cause", keys, err)
	}
}

// unreadableKMS signs and does not give its public key, as a policy that allows only signing.
type unreadableKMS struct {
	*mockKMS
	err error
}

func (k unreadableKMS) PublicKey(context.Context) ([]byte, error) { return nil, k.err }

// TestTheOnBoxKeysCannotPlantTheBoundaryThatRetiresThem: somebody who holds an on-box key
// writes the marker of a key transition first, signed with it. It does not pass for a marker
// of the off-box key, so the genuine boundary is still recorded.
func TestTheOnBoxKeysCannotPlantTheBoundaryThatRetiresThem(t *testing.T) {
	ctx := context.Background()
	kms := newMockKMS(t)
	retired, inUse := onBoxKey(t), onBoxKey(t)
	fingerprint := func(key ed25519.PrivateKey) string {
		return audit.KeyFingerprint(key.Public().(ed25519.PublicKey))
	}
	genuine, err := audit.NewSigner(inUse,
		audit.WithPriorKeys(retired.Public().(ed25519.PublicKey)), audit.WithCheckpointKey(kms))
	if err != nil {
		t.Fatal(err)
	}
	for name, held := range map[string]ed25519.PrivateKey{"the retired key": retired, "the key in use": inUse} {
		t.Run(name, func(t *testing.T) {
			planter, err := audit.NewSigner(inUse, audit.WithCheckpointKey(onBoxAsOffBox{held, kms.KeyID()}))
			if err != nil {
				t.Fatal(err)
			}
			st := signedStore(t, genuine)
			tenant := provisionTenant(t, st)
			appendEvents(t, st, tenant, 2)
			// record says whether the ledger already carried the boundary for signer.
			record := func(signer *audit.Signer) (existed bool) {
				t.Helper()
				tail := headOf(t, st, tenant)
				if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
					var err error
					_, existed, err = audit.RecordKeyRotation(ctx, sc.Audit(), signer, audit.KeyRotationEvidence{
						Tenant: tenant.String(), PriorFingerprint: fingerprint(retired),
						PriorLastSeq: tail, NewFingerprint: fingerprint(inUse),
					})
					return err
				}); err != nil {
					t.Fatal(err)
				}
				return existed
			}
			if record(planter) {
				t.Fatal("the ledger carried a boundary before anybody wrote one")
			}
			if record(genuine) {
				t.Fatalf("a boundary signed with %s stands in for the one only the off-box key signs", name)
			}
			if !record(genuine) {
				t.Fatal("the genuine boundary is recorded twice")
			}
		})
	}
}

// onBoxAsOffBox signs with an on-box key what only the off-box key may sign, under its name.
type onBoxAsOffBox struct {
	key  ed25519.PrivateKey
	name string
}

func (k onBoxAsOffBox) SignCheckpoint(_ context.Context, preimage []byte) ([]byte, error) {
	return ed25519.Sign(k.key, preimage), nil
}
func (k onBoxAsOffBox) PublicKey(context.Context) ([]byte, error) {
	return k.key.Public().(ed25519.PublicKey), nil
}
func (k onBoxAsOffBox) Algorithm() audit.SigAlg { return audit.AlgEd25519 }
func (k onBoxAsOffBox) KeyID() string           { return k.name }
