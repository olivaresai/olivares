// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package residency_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/residency"
)

// The Community build is single-region: a residency configuration refuses the boot
// naming Business, no configuration is single-region mode, and that mode serves
// every tenant and leaves the store unwrapped.
func TestCommunityResidencyIsSingleRegion(t *testing.T) {
	for _, tc := range []struct {
		home  string
		known []string
	}{{"eu", nil}, {" EU ", []string{"us"}}, {"", []string{"us"}}} {
		reg, err := residency.NewRegistry(tc.home, tc.known)
		if !errors.Is(err, residency.ErrResidencyRequiresBusiness) || reg != nil || !strings.Contains(err.Error(), "Business") {
			t.Fatalf("NewRegistry(%q, %v) = %v, %v; want the refusal naming Business", tc.home, tc.known, reg, err)
		}
	}
	reg, err := residency.NewRegistry(" ", []string{"", " "})
	if err != nil || reg != nil {
		t.Fatalf("NewRegistry with no region = %v, %v; want single-region mode", reg, err)
	}
	if reg.Enforces() || reg.Home() != "" || reg.Known() != nil || !reg.Serves("eu") || !reg.Serves("") {
		t.Fatal("single-region mode must serve every tenant and enforce nothing")
	}
	if reg.ValidatePin("") != nil || !errors.Is(reg.ValidatePin("eu"), residency.ErrResidencyRequiresBusiness) {
		t.Fatal("only an unpinned tenant is valid in the Community build")
	}
	st := openStore(t)
	t.Cleanup(func() { _ = st.Close() })
	if residency.Guard(st, reg, nil) != st {
		t.Fatal("Guard must return the store unchanged in single-region mode")
	}
}
