// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package engine

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/olivaresai/olivares/core/store"
)

func testEd25519Key(seed byte) ed25519.PrivateKey {
	var raw [ed25519.SeedSize]byte
	for i := range raw {
		raw[i] = seed + byte(i)
	}
	return ed25519.NewKeyFromSeed(raw[:])
}

func TestDRCoordinationObjectsReturnsFreshCopy(t *testing.T) {
	t.Parallel()

	first := DRCoordinationObjects()
	if len(first) == 0 {
		t.Fatal("DRCoordinationObjects() returned empty slice")
	}
	orig := first[0]
	first[0] = DRCoordinationObject{}
	second := DRCoordinationObjects()
	if second[0] != orig {
		t.Fatalf("DRCoordinationObjects() did not return an independent copy: got %+v, want %+v", second[0], orig)
	}
}

func TestObserveSelectedCustodyValidation(t *testing.T) {
	t.Parallel()

	kAudit := testEd25519Key(1)
	kCatalog := testEd25519Key(2)
	kPolicy := testEd25519Key(3)

	t.Run("valid three signers across loader modes", func(t *testing.T) {
		t.Parallel()
		obs, err := ObserveSelectedCustody(
			SelectedSigner{Purpose: "audit", LoaderMode: "minted", Key: kAudit},
			SelectedSigner{Purpose: "catalog", LoaderMode: "byok-env", Key: kCatalog},
			SelectedSigner{Purpose: "policy", LoaderMode: "cmek", Key: kPolicy},
		)
		if err != nil {
			t.Fatalf("ObserveSelectedCustody() error = %v", err)
		}
		if obs == (CustodyObservation{}) {
			t.Fatal("ObserveSelectedCustody() returned zero observation")
		}
	})

	t.Run("rejects wrong signer count", func(t *testing.T) {
		t.Parallel()
		if _, err := ObserveSelectedCustody(); err == nil {
			t.Fatal("ObserveSelectedCustody() with 0 signers succeeded, want error")
		}
		if _, err := ObserveSelectedCustody(
			SelectedSigner{Purpose: "audit", LoaderMode: "minted", Key: kAudit},
			SelectedSigner{Purpose: "catalog", LoaderMode: "minted", Key: kCatalog},
		); err == nil {
			t.Fatal("ObserveSelectedCustody() with 2 signers succeeded, want error")
		}
		if _, err := ObserveSelectedCustody(
			SelectedSigner{Purpose: "audit", LoaderMode: "minted", Key: kAudit},
			SelectedSigner{Purpose: "catalog", LoaderMode: "minted", Key: kCatalog},
			SelectedSigner{Purpose: "policy", LoaderMode: "minted", Key: kPolicy},
			SelectedSigner{Purpose: "extra", LoaderMode: "minted", Key: kPolicy},
		); err == nil {
			t.Fatal("ObserveSelectedCustody() with 4 signers succeeded, want error")
		}
	})

	t.Run("rejects unsupported loader mode", func(t *testing.T) {
		t.Parallel()
		if _, err := ObserveSelectedCustody(
			SelectedSigner{Purpose: "audit", LoaderMode: "invalid-mode", Key: kAudit},
			SelectedSigner{Purpose: "catalog", LoaderMode: "minted", Key: kCatalog},
			SelectedSigner{Purpose: "policy", LoaderMode: "minted", Key: kPolicy},
		); err == nil {
			t.Fatal("expected error for unsupported loader mode")
		}
	})

	t.Run("rejects non-Ed25519 private key length", func(t *testing.T) {
		t.Parallel()
		if _, err := ObserveSelectedCustody(
			SelectedSigner{Purpose: "audit", LoaderMode: "minted", Key: ed25519.PrivateKey{1, 2, 3}},
			SelectedSigner{Purpose: "catalog", LoaderMode: "minted", Key: kCatalog},
			SelectedSigner{Purpose: "policy", LoaderMode: "minted", Key: kPolicy},
		); err == nil {
			t.Fatal("expected error for short private key")
		}
	})

	t.Run("rejects wrong purpose order and duplicate purposes", func(t *testing.T) {
		t.Parallel()
		if _, err := ObserveSelectedCustody(
			SelectedSigner{Purpose: "catalog", LoaderMode: "minted", Key: kCatalog},
			SelectedSigner{Purpose: "audit", LoaderMode: "minted", Key: kAudit},
			SelectedSigner{Purpose: "policy", LoaderMode: "minted", Key: kPolicy},
		); err == nil {
			t.Fatal("expected error for out-of-order purposes")
		}
		if _, err := ObserveSelectedCustody(
			SelectedSigner{Purpose: "audit", LoaderMode: "minted", Key: kAudit},
			SelectedSigner{Purpose: "audit", LoaderMode: "minted", Key: kCatalog},
			SelectedSigner{Purpose: "policy", LoaderMode: "minted", Key: kPolicy},
		); err == nil {
			t.Fatal("expected error for duplicate purposes")
		}
	})
}

func TestBootPublicationNilAndZeroSafety(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	var nilPub *BootPublication
	if got := nilPub.CustodyRequirement(); !reflect.DeepEqual(got, CustodyRequirement{}) {
		t.Fatalf("nil BootPublication.CustodyRequirement() = %+v, want zero", got)
	}
	if _, err := nilPub.Open(ctx, nil, CustodyObservation{}, nil); err == nil {
		t.Fatal("nil BootPublication.Open() succeeded, want error")
	}
	nilPub.Close()

	zeroPub := &BootPublication{}
	if got := zeroPub.CustodyRequirement(); !reflect.DeepEqual(got, CustodyRequirement{}) {
		t.Fatalf("zero BootPublication.CustodyRequirement() = %+v, want zero", got)
	}
	if _, err := zeroPub.Open(ctx, nil, CustodyObservation{}, nil); err == nil {
		t.Fatal("zero BootPublication.Open() succeeded, want error")
	}
	zeroPub.Close()
}

func TestIsRestoreRefusal(t *testing.T) {
	t.Parallel()

	for _, err := range []error{
		ErrRestorePublicationBusy,
		ErrRestoreCoordinationUnknown,
		ErrRestorePublicationFenced,
		fmt.Errorf("wrapped: %w", ErrRestorePublicationBusy),
		fmt.Errorf("wrapped: %w", ErrRestoreCoordinationUnknown),
		fmt.Errorf("wrapped: %w", ErrRestorePublicationFenced),
	} {
		if !IsRestoreRefusal(err) {
			t.Errorf("IsRestoreRefusal(%v) = false, want true", err)
		}
	}

	for _, err := range []error{
		nil,
		ErrRestoreControlConflict,
		errors.New("unrelated"),
	} {
		if IsRestoreRefusal(err) {
			t.Errorf("IsRestoreRefusal(%v) = true, want false", err)
		}
	}
}

func TestOfflineDatabaseOnboardingSeams(t *testing.T) {
	t.Parallel()

	if routines := ProvisionedRoutines(); len(routines) == 0 {
		t.Fatal("ProvisionedRoutines() returned empty slice")
	}

	for _, eng := range []store.Engine{store.EngineSQLite, store.EnginePostgres} {
		versions, err := CoreMigrationPlanVersions(eng)
		if err != nil {
			t.Fatalf("CoreMigrationPlanVersions(%q) error = %v", eng, err)
		}
		if len(versions) == 0 {
			t.Fatalf("CoreMigrationPlanVersions(%q) returned no versions", eng)
		}
		for i := 1; i < len(versions); i++ {
			if versions[i] <= versions[i-1] {
				t.Fatalf("CoreMigrationPlanVersions(%q) not strictly ascending: %v", eng, versions)
			}
		}
	}
	if _, err := CoreMigrationPlanVersions(store.Engine("unknown")); err == nil {
		t.Fatal("CoreMigrationPlanVersions(unknown) succeeded, want error")
	}

	plan, err := RenderedCoreMigrationPlan(store.EngineSQLite)
	if err != nil {
		t.Fatalf("RenderedCoreMigrationPlan(sqlite) error = %v", err)
	}
	if len(plan) == 0 {
		t.Fatal("RenderedCoreMigrationPlan(sqlite) returned empty map")
	}
	if _, err := RenderedCoreMigrationPlan(store.Engine("unknown")); err == nil {
		t.Fatal("RenderedCoreMigrationPlan(unknown) succeeded, want error")
	}
}
