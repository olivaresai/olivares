// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package s3archive

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
)

func TestDescriptorContractCoverage(t *testing.T) {
	out := New()
	desc := out.Descriptor()
	if desc.Name != Name || Name != "olivares.s3archive" {
		t.Fatalf("Descriptor().Name = %q, Name = %q", desc.Name, Name)
	}
	if desc.Version != "0.1.0" {
		t.Fatalf("Descriptor().Version = %q, want 0.1.0", desc.Version)
	}
	if desc.APIVersion != sdk.APIVersion {
		t.Fatalf("Descriptor().APIVersion = %q, want %q", desc.APIVersion, sdk.APIVersion)
	}
	if desc.Type != sdk.TypeOutput {
		t.Fatalf("Descriptor().Type = %q, want %q", desc.Type, sdk.TypeOutput)
	}
	if desc.Title == "" || desc.Description == "" {
		t.Fatalf("Descriptor title and description must be non-empty: %+v", desc)
	}
}

func TestErrBusinessRequiredIdentityCoverage(t *testing.T) {
	out := New()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := out.Open(ctx, sdk.Config{}); !errors.Is(err, ErrBusinessRequired) {
		t.Fatalf("Open() = %v, want ErrBusinessRequired", err)
	}
	if err := out.Notify(ctx, sdk.Notification{}); !errors.Is(err, ErrBusinessRequired) {
		t.Fatalf("Notify() = %v, want ErrBusinessRequired", err)
	}
	if _, err := out.Put(ctx, "k", nil, PutOptions{}); !errors.Is(err, ErrBusinessRequired) {
		t.Fatalf("Put() = %v, want ErrBusinessRequired", err)
	}
	if _, err := out.ListObjectVersions(ctx, ""); !errors.Is(err, ErrBusinessRequired) {
		t.Fatalf("ListObjectVersions() = %v, want ErrBusinessRequired", err)
	}
	if _, err := out.SetObjectLegalHold(ctx, "k", "v1", false); !errors.Is(err, ErrBusinessRequired) {
		t.Fatalf("SetObjectLegalHold(false) = %v, want ErrBusinessRequired", err)
	}
	if err := out.Close(ctx); err != nil {
		t.Fatalf("Close() with canceled context = %v, want nil", err)
	}
}

func TestZeroValueReceiptsAndTypesCoverage(t *testing.T) {
	out := New()
	ctx := context.Background()

	opts := PutOptions{
		ContentSHA256: "deadbeef",
		RetainUntil:   time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC),
		LegalHold:     true,
	}
	receipt, err := out.Put(ctx, "tenant/seg-001", []byte("payload"), opts)
	if !errors.Is(err, ErrBusinessRequired) {
		t.Fatalf("Put() err = %v, want ErrBusinessRequired", err)
	}
	if receipt != (Receipt{}) {
		t.Fatalf("Put() receipt = %+v, want zero Receipt", receipt)
	}

	for _, hold := range []bool{true, false} {
		rec, err := out.SetObjectLegalHold(ctx, "tenant/seg-001", "ver-1", hold)
		if !errors.Is(err, ErrBusinessRequired) {
			t.Fatalf("SetObjectLegalHold(%v) err = %v, want ErrBusinessRequired", hold, err)
		}
		if rec != (Receipt{}) {
			t.Fatalf("SetObjectLegalHold(%v) receipt = %+v, want zero Receipt", hold, rec)
		}
	}

	versions, err := out.ListObjectVersions(ctx, "")
	if !errors.Is(err, ErrBusinessRequired) {
		t.Fatalf("ListObjectVersions() err = %v, want ErrBusinessRequired", err)
	}
	if versions != nil {
		t.Fatalf("ListObjectVersions() = %+v, want nil", versions)
	}

	ov := ObjectVersion{Key: "tenant/seg-001", VersionID: "ver-1", IsLatest: true}
	if ov.Key != "tenant/seg-001" || ov.VersionID != "ver-1" || !ov.IsLatest {
		t.Fatalf("unexpected ObjectVersion: %+v", ov)
	}
}
