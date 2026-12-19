// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package engine

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func TestProvisionedRoutinesAndCoreMigrationPlanVersionsP14(t *testing.T) {
	t.Parallel()

	routines := ProvisionedRoutines()
	if len(routines) == 0 {
		t.Fatalf("ProvisionedRoutines() returned empty slice")
	}
	for _, r := range routines {
		if strings.TrimSpace(r) == "" {
			t.Fatalf("ProvisionedRoutines() contained blank entry: %#v", routines)
		}
	}

	for _, eng := range store.SupportedEngines() {
		versions, err := CoreMigrationPlanVersions(eng)
		if err != nil {
			t.Fatalf("CoreMigrationPlanVersions(%q) unexpected error: %v", eng, err)
		}
		if len(versions) == 0 {
			t.Fatalf("CoreMigrationPlanVersions(%q) returned empty plan", eng)
		}
		for i := 1; i < len(versions); i++ {
			if versions[i] <= versions[i-1] {
				t.Fatalf("CoreMigrationPlanVersions(%q) not strictly ascending at %d: %v", eng, i, versions)
			}
		}
	}

	if _, err := CoreMigrationPlanVersions(store.Engine("unsupported")); err == nil {
		t.Fatalf("CoreMigrationPlanVersions(unsupported) = nil, want error")
	}
}

func TestRenderProvisionSQLP14(t *testing.T) {
	t.Parallel()

	t.Run("single-role spec renders steps and redacts password", func(t *testing.T) {
		t.Parallel()
		secret := "p14-" + "secret-password-value"
		steps, err := RenderProvisionSQL(store.PgProvisionSpec{
			Database: "olivares_p14",
			App: store.PgRole{
				Name:     "olivares_app",
				Password: secret,
			},
		})
		if err != nil {
			t.Fatalf("RenderProvisionSQL(single-role) unexpected error: %v", err)
		}
		if len(steps) == 0 {
			t.Fatalf("RenderProvisionSQL(single-role) returned 0 steps")
		}
		for _, step := range steps {
			if strings.Contains(step.SQL, secret) {
				t.Fatalf("rendered SQL leaked password literal in step %q", step.Label)
			}
		}
	})

	t.Run("split-owner spec renders steps", func(t *testing.T) {
		t.Parallel()
		steps, err := RenderProvisionSQL(store.PgProvisionSpec{
			Database: "olivares_p14_split",
			App: store.PgRole{
				Name:     "olivares_app",
				Password: "app-secret-value",
			},
			Owner: store.PgRole{
				Name:     "olivares_owner",
				Password: "owner-" + "secret-value",
			},
		})
		if err != nil {
			t.Fatalf("RenderProvisionSQL(split-owner) unexpected error: %v", err)
		}
		if len(steps) == 0 {
			t.Fatalf("RenderProvisionSQL(split-owner) returned 0 steps")
		}
	})

	t.Run("invalid SQL identifier rejected", func(t *testing.T) {
		t.Parallel()
		_, err := RenderProvisionSQL(store.PgProvisionSpec{
			Database: "bad;DROP TABLE users",
			App: store.PgRole{
				Name:     "olivares_app",
				Password: "pw",
			},
		})
		if err == nil {
			t.Fatalf("RenderProvisionSQL(invalid database identifier) = nil, want error")
		}
	})
}

func TestDirectoryRetirementAuthorityGuardP14(t *testing.T) {
	t.Parallel()

	if DirectoryRetirementDefinitive == DirectoryRetirementAgentBindingRemains {
		t.Fatalf("directory retirement codes must be distinct")
	}

	// Passing nil as the raw store must fail closed with ErrDirectoryRetirementAuthority.
	_, err := RetireUser(context.Background(), nil, RetireUserRequest{
		UserID:          model.ID("usr-p14"),
		ExpectedVersion: 1,
		Actor:           "admin-p14",
		ActorKind:       "user",
	})
	if !errors.Is(err, ErrDirectoryRetirementAuthority) {
		t.Fatalf("RetireUser(nil store) error = %v, want ErrDirectoryRetirementAuthority", err)
	}

	_, err = RetireDirectoryPrincipal(context.Background(), nil, RetireDirectoryPrincipalRequest{
		TenantID:        model.TenantID("t-p14"),
		PrincipalKind:   model.DirectoryPrincipalAgent,
		SourceID:        model.ID("agt-p14"),
		ExpectedVersion: 1,
		Actor:           "admin-p14",
		ActorKind:       "user",
	})
	if !errors.Is(err, ErrDirectoryRetirementAuthority) {
		t.Fatalf("RetireDirectoryPrincipal(nil store) error = %v, want ErrDirectoryRetirementAuthority", err)
	}
}

func TestReExportedErrorSentinelsNonNilP14(t *testing.T) {
	t.Parallel()

	sentinels := []struct {
		name string
		err  error
	}{
		{name: "ErrCoreSchemaVersionAhead", err: ErrCoreSchemaVersionAhead},
		{name: "ErrCoreSchemaVersionUnrecognized", err: ErrCoreSchemaVersionUnrecognized},
		{name: "ErrModuleSchemaVersionAhead", err: ErrModuleSchemaVersionAhead},
		{name: "ErrGuardManifestNoEdge", err: ErrGuardManifestNoEdge},
		{name: "ErrDirectoryRetirementAuthority", err: ErrDirectoryRetirementAuthority},
	}

	for _, s := range sentinels {
		if s.err == nil {
			t.Fatalf("%s is nil, want non-nil sentinel", s.name)
		}
	}
}
