// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package s3archive

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
)

func TestDescriptorContractFieldsP67(t *testing.T) {
	desc := New().Descriptor()
	if desc.Name != Name {
		t.Errorf("Descriptor.Name = %q, want %q", desc.Name, Name)
	}
	if desc.Version != "0.1.0" {
		t.Errorf("Descriptor.Version = %q, want %q", desc.Version, "0.1.0")
	}
	if desc.APIVersion != sdk.APIVersion {
		t.Errorf("Descriptor.APIVersion = %q, want %q", desc.APIVersion, sdk.APIVersion)
	}
	if desc.Type != sdk.TypeOutput {
		t.Errorf("Descriptor.Type = %q, want %q", desc.Type, sdk.TypeOutput)
	}
	if desc.Title == "" || desc.Description == "" {
		t.Errorf("Descriptor Title/Description must not be empty: %+v", desc)
	}
}

func TestAllOperationsReturnErrBusinessRequiredWithErrorsIsP67(t *testing.T) {
	ctx := context.Background()
	out := New()

	if err := out.Open(ctx, sdk.Config{}); !errors.Is(err, ErrBusinessRequired) {
		t.Errorf("Open error = %v, want ErrBusinessRequired", err)
	}
	if err := out.Notify(ctx, sdk.Notification{}); !errors.Is(err, ErrBusinessRequired) {
		t.Errorf("Notify error = %v, want ErrBusinessRequired", err)
	}

	opts := PutOptions{
		ContentSHA256: "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
		RetainUntil:   time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC),
		LegalHold:     true,
	}
	receipt, err := out.Put(ctx, "audit/2026/segment-001.jsonl", []byte(`{"id":"1"}`), opts)
	if !errors.Is(err, ErrBusinessRequired) {
		t.Errorf("Put error = %v, want ErrBusinessRequired", err)
	}
	if receipt != (Receipt{}) {
		t.Errorf("Put returned non-zero Receipt %+v on refusal", receipt)
	}

	versions, err := out.ListObjectVersions(ctx, "audit/2026/")
	if !errors.Is(err, ErrBusinessRequired) {
		t.Errorf("ListObjectVersions error = %v, want ErrBusinessRequired", err)
	}
	if versions != nil {
		t.Errorf("ListObjectVersions returned non-nil slice %+v on refusal", versions)
	}

	holdReceipt, err := out.SetObjectLegalHold(ctx, "audit/2026/segment-001.jsonl", "ver-1", true)
	if !errors.Is(err, ErrBusinessRequired) {
		t.Errorf("SetObjectLegalHold error = %v, want ErrBusinessRequired", err)
	}
	if holdReceipt != (Receipt{}) {
		t.Errorf("SetObjectLegalHold returned non-zero Receipt %+v on refusal", holdReceipt)
	}
}

func TestOperationsWithCanceledContextAndIdempotentCloseP67(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	out := New()
	if err := out.Open(ctx, sdk.Config{}); !errors.Is(err, ErrBusinessRequired) {
		t.Errorf("Open with canceled ctx = %v, want ErrBusinessRequired", err)
	}
	if err := out.Notify(ctx, sdk.Notification{}); !errors.Is(err, ErrBusinessRequired) {
		t.Errorf("Notify with canceled ctx = %v, want ErrBusinessRequired", err)
	}
	if _, err := out.Put(ctx, "k", nil, PutOptions{}); !errors.Is(err, ErrBusinessRequired) {
		t.Errorf("Put with canceled ctx = %v, want ErrBusinessRequired", err)
	}
	if _, err := out.ListObjectVersions(ctx, ""); !errors.Is(err, ErrBusinessRequired) {
		t.Errorf("ListObjectVersions with canceled ctx = %v, want ErrBusinessRequired", err)
	}
	if _, err := out.SetObjectLegalHold(ctx, "k", "v", false); !errors.Is(err, ErrBusinessRequired) {
		t.Errorf("SetObjectLegalHold with canceled ctx = %v, want ErrBusinessRequired", err)
	}

	for i := 0; i < 3; i++ {
		if err := out.Close(ctx); err != nil {
			t.Fatalf("Close iteration %d returned error: %v", i, err)
		}
	}
}

func TestZeroValueOutputMatchesNewBehaviorP67(t *testing.T) {
	var zero Output
	var iface sdk.OutputConnector = &zero
	fromNew := New()

	if !reflect.DeepEqual(iface.Descriptor(), fromNew.Descriptor()) {
		t.Fatalf("zero-value Descriptor = %+v, want %+v", iface.Descriptor(), fromNew.Descriptor())
	}

	ctx := context.Background()
	if err := iface.Open(ctx, sdk.Config{}); !errors.Is(err, ErrBusinessRequired) {
		t.Errorf("zero-value Open = %v, want ErrBusinessRequired", err)
	}
	if err := iface.Notify(ctx, sdk.Notification{}); !errors.Is(err, ErrBusinessRequired) {
		t.Errorf("zero-value Notify = %v, want ErrBusinessRequired", err)
	}
	if err := iface.Close(ctx); err != nil {
		t.Errorf("zero-value Close = %v, want nil", err)
	}
}

func TestOutputConcurrentCallsSafeP67(t *testing.T) {
	out := New()
	ctx := context.Background()

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 25; i++ {
				if out.Descriptor().Name != Name {
					t.Errorf("unexpected descriptor name")
					return
				}
				if err := out.Open(ctx, sdk.Config{}); !errors.Is(err, ErrBusinessRequired) {
					t.Errorf("concurrent Open = %v, want ErrBusinessRequired", err)
					return
				}
				if _, err := out.Put(ctx, "seg", []byte("data"), PutOptions{}); !errors.Is(err, ErrBusinessRequired) {
					t.Errorf("concurrent Put = %v, want ErrBusinessRequired", err)
					return
				}
				if _, err := out.ListObjectVersions(ctx, "seg"); !errors.Is(err, ErrBusinessRequired) {
					t.Errorf("concurrent ListObjectVersions = %v, want ErrBusinessRequired", err)
					return
				}
				if _, err := out.SetObjectLegalHold(ctx, "seg", "v1", true); !errors.Is(err, ErrBusinessRequired) {
					t.Errorf("concurrent SetObjectLegalHold = %v, want ErrBusinessRequired", err)
					return
				}
				if err := out.Close(ctx); err != nil {
					t.Errorf("concurrent Close = %v, want nil", err)
					return
				}
			}
		}()
	}
	wg.Wait()
}
