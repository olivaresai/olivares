// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package residency_test

import (
	"context"
	"testing"

	"github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/residency"
	"github.com/olivaresai/olivares/core/store"
)

func TestInferenceGeoCompatible(t *testing.T) {
	t.Parallel()
	cases := []struct {
		pin, geo string
		want     bool
	}{
		{"", "us", true},        // unpinned: any geo
		{"", "", true},          // unpinned + unknown geo
		{"eu", "eu", true},      // in-region
		{"eu", "EU", true},      // case-insensitive
		{"us", "us", true},      // in-region
		{"eu", "us", false},     // crosses region
		{"eu", "global", false}, // global may route anywhere: not in-region
		{"eu", "", false},       // residency unprovable when pinned
		{"us", "not_available", false},
	}
	for _, c := range cases {
		if got := residency.InferenceGeoCompatible(c.pin, c.geo); got != c.want {
			t.Errorf("InferenceGeoCompatible(%q,%q) = %v, want %v", c.pin, c.geo, got, c.want)
		}
	}
	if got := residency.AllowedInferenceGeos(""); got != nil {
		t.Errorf("unpinned AllowedInferenceGeos = %v, want nil", got)
	}
	if got := residency.AllowedInferenceGeos("eu"); len(got) != 1 || got[0] != "eu" {
		t.Errorf("eu AllowedInferenceGeos = %v, want [eu]", got)
	}
}

func openStore(t *testing.T) store.Store {
	t.Helper()
	st, err := engine.Open(context.Background(), store.Config{Engine: store.EngineSQLite, DSN: ":memory:"}, nil)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if err := st.System(context.Background(), func(sys store.SystemScope) error {
		_, e := sys.EnsureSystemTenant(context.Background())
		return e
	}); err != nil {
		t.Fatalf("ensure system tenant: %v", err)
	}
	return st
}
