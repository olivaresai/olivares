// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessioncockpit

import (
	"context"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/sdk"
)

func TestPlaceholderDescriptorFieldsP45(t *testing.T) {
	t.Parallel()

	p := NewPlaceholder()
	d := p.Descriptor()

	if d.Name != "olivares.session-cockpit" {
		t.Errorf("Descriptor.Name = %q, want %q", d.Name, "olivares.session-cockpit")
	}
	if d.Version != "0.1.0" {
		t.Errorf("Descriptor.Version = %q, want %q", d.Version, "0.1.0")
	}
	if d.APIVersion != sdk.APIVersion {
		t.Errorf("Descriptor.APIVersion = %q, want %q", d.APIVersion, sdk.APIVersion)
	}
	if d.Type != sdk.TypeModule {
		t.Errorf("Descriptor.Type = %q, want %q", d.Type, sdk.TypeModule)
	}
	if d.Title == "" {
		t.Error("Descriptor.Title must be non-empty")
	}
	if d.Description == "" {
		t.Error("Descriptor.Description must be non-empty")
	}
}

func TestPlaceholderLifecycleNoOpsP45(t *testing.T) {
	t.Parallel()

	p := NewPlaceholder()
	if err := p.Init(context.Background(), nil); err != nil {
		t.Fatalf("Init(background, nil) = %v, want nil", err)
	}
	if err := p.Start(context.Background()); err != nil {
		t.Fatalf("Start(background) = %v, want nil", err)
	}
	if err := p.Stop(context.Background()); err != nil {
		t.Fatalf("Stop(background) = %v, want nil", err)
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := p.Init(canceled, nil); err != nil {
		t.Fatalf("Init(canceled, nil) = %v, want nil", err)
	}
	if err := p.Start(canceled); err != nil {
		t.Fatalf("Start(canceled) = %v, want nil", err)
	}
	if err := p.Stop(canceled); err != nil {
		t.Fatalf("Stop(canceled) = %v, want nil", err)
	}
}

func TestPlaceholderAPINamespaceMatchesConstantP45(t *testing.T) {
	t.Parallel()

	p := NewPlaceholder()
	if p == nil {
		t.Fatal("NewPlaceholder() returned nil")
	}

	var apiMod api.Module = p
	var sdkMod sdk.Module = p
	if apiMod.APINamespace() != Namespace {
		t.Fatalf("APINamespace() = %q, want %q", apiMod.APINamespace(), Namespace)
	}
	if sdkMod.Descriptor().Name == "" {
		t.Fatal("sdk.Module Descriptor().Name is empty")
	}
}

func TestPlaceholderPermissionsSliceIsolationP45(t *testing.T) {
	t.Parallel()

	p := NewPlaceholder()
	first := p.Permissions()
	if len(first) != 1 || first[0] != PermAvailabilityRead {
		t.Fatalf("first Permissions() = %v, want [%s]", first, PermAvailabilityRead)
	}

	// Mutate caller's slice and verify subsequent calls are unaffected.
	first[0] = auth.Permission("mutated:permission")
	second := p.Permissions()
	if len(second) != 1 || second[0] != PermAvailabilityRead {
		t.Fatalf("second Permissions() = %v, want [%s]", second, PermAvailabilityRead)
	}
}

func TestPlaceholderAPIRoutesNilAndConcurrentSafetyP45(t *testing.T) {
	t.Parallel()

	p := NewPlaceholder()
	// APIRoutes is a no-op and must not dereference a nil registrar.
	p.APIRoutes(nil)

	const workers = 8
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				if p.APINamespace() != Namespace {
					t.Errorf("concurrent APINamespace() mismatch")
				}
				if len(p.Permissions()) != 1 {
					t.Errorf("concurrent Permissions() length mismatch")
				}
				if p.Descriptor().Name != "olivares.session-cockpit" {
					t.Errorf("concurrent Descriptor().Name mismatch")
				}
				p.APIRoutes(nil)
			}
		}()
	}
	wg.Wait()
}
