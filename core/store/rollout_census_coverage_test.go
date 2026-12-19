// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package store

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestRolloutModeValidAndValidClassification(t *testing.T) {
	cases := []struct {
		mode       RolloutMode
		valid      bool
		classified bool
	}{
		{RolloutEnforced, true, true},
		{RolloutLegacyCompat, true, true},
		{RolloutPolicyOptional, true, false},
		{"", false, false},
		{"unrestricted", false, false},
	}
	for _, tc := range cases {
		if got := tc.mode.Valid(); got != tc.valid {
			t.Errorf("RolloutMode(%q).Valid() = %v, want %v", tc.mode, got, tc.valid)
		}
		if got := tc.mode.ValidClassification(); got != tc.classified {
			t.Errorf("RolloutMode(%q).ValidClassification() = %v, want %v", tc.mode, got, tc.classified)
		}
	}
}

func TestRolloutControlValidate(t *testing.T) {
	valid := RolloutControl{
		Key:          "eventing.egress.destination.v1",
		WitnessTable: "eventing_egress_rules",
		LegacyMode:   RolloutLegacyCompat,
		FreshMode:    RolloutEnforced,
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid.Validate() = %v, want nil", err)
	}

	invalidCases := []struct {
		name string
		ctrl RolloutControl
	}{
		{
			name: "empty key",
			ctrl: RolloutControl{Key: "", WitnessTable: "valid_tbl", LegacyMode: RolloutLegacyCompat, FreshMode: RolloutEnforced},
		},
		{
			name: "key missing version suffix",
			ctrl: RolloutControl{Key: "eventing.egress", WitnessTable: "valid_tbl", LegacyMode: RolloutLegacyCompat, FreshMode: RolloutEnforced},
		},
		{
			name: "key uppercase",
			ctrl: RolloutControl{Key: "Eventing.egress.v1", WitnessTable: "valid_tbl", LegacyMode: RolloutLegacyCompat, FreshMode: RolloutEnforced},
		},
		{
			name: "empty witness table",
			ctrl: RolloutControl{Key: "mod.ctrl.v2", WitnessTable: "", LegacyMode: RolloutLegacyCompat, FreshMode: RolloutEnforced},
		},
		{
			name: "witness table starts with digit",
			ctrl: RolloutControl{Key: "mod.ctrl.v2", WitnessTable: "1tbl", LegacyMode: RolloutLegacyCompat, FreshMode: RolloutEnforced},
		},
		{
			name: "witness table too long",
			ctrl: RolloutControl{Key: "mod.ctrl.v2", WitnessTable: "a" + strings.Repeat("b", 40), LegacyMode: RolloutLegacyCompat, FreshMode: RolloutEnforced},
		},
		{
			name: "unclassifiable legacy mode",
			ctrl: RolloutControl{Key: "mod.ctrl.v1", WitnessTable: "valid_tbl", LegacyMode: RolloutPolicyOptional, FreshMode: RolloutEnforced},
		},
		{
			name: "unclassifiable fresh mode",
			ctrl: RolloutControl{Key: "mod.ctrl.v1", WitnessTable: "valid_tbl", LegacyMode: RolloutLegacyCompat, FreshMode: RolloutPolicyOptional},
		},
	}
	for _, tc := range invalidCases {
		err := tc.ctrl.Validate()
		if !errors.Is(err, ErrInvalidDescriptor) {
			t.Errorf("%s: Validate() = %v, want ErrInvalidDescriptor", tc.name, err)
		}
	}
}

func TestReadinessReadyAndCause(t *testing.T) {
	if r := (Readiness{}); r.Ready() || r.Cause() != "census_incomplete:not_computed" {
		t.Fatalf("zero Readiness: Ready()=%v Cause()=%q", r.Ready(), r.Cause())
	}
	if r := (Readiness{Computed: true}); !r.Ready() || r.Cause() != "" {
		t.Fatalf("computed empty Readiness: Ready()=%v Cause()=%q", r.Ready(), r.Cause())
	}
	if r := (Readiness{Computed: true, Causes: []string{"missing_reader", "second"}}); r.Ready() || r.Cause() != "census_incomplete:missing_reader" {
		t.Fatalf("computed with causes: Ready()=%v Cause()=%q", r.Ready(), r.Cause())
	}
	if r := (Readiness{Computed: false, Causes: []string{"ignored"}}); r.Ready() || r.Cause() != "census_incomplete:not_computed" {
		t.Fatalf("uncomputed with causes: Ready()=%v Cause()=%q", r.Ready(), r.Cause())
	}
}

func TestBootProgressContext(t *testing.T) {
	base := context.Background()
	if got := WithBootProgress(base, nil); got != base {
		t.Fatal("WithBootProgress(ctx, nil) should return original context")
	}
	// Reporting on a context without a callback must be a safe no-op.
	ReportBootProgress(base, "prepareSchema")

	var steps []string
	ctx := WithBootProgress(base, func(step string) {
		steps = append(steps, step)
	})
	ReportBootProgress(ctx, "prepareSchema")
	ReportBootProgress(ctx, "verifyReadiness")
	want := []string{"prepareSchema", "verifyReadiness"}
	if !slices.Equal(steps, want) {
		t.Fatalf("steps = %v, want %v", steps, want)
	}
}

func TestSupportedEngines(t *testing.T) {
	got := SupportedEngines()
	want := []Engine{EngineSQLite, EnginePostgres}
	if !slices.Equal(got, want) {
		t.Fatalf("SupportedEngines() = %v, want %v", got, want)
	}
	// Mutating the returned slice must not affect subsequent calls.
	got[0] = "mutated"
	if !slices.Equal(SupportedEngines(), want) {
		t.Fatalf("SupportedEngines() mutated across calls: %v", SupportedEngines())
	}
}
