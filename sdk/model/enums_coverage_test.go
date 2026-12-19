// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package model_test

import (
	"testing"

	"github.com/olivaresai/olivares/sdk/model"
)

func TestAccessModeValidTableCoverage(t *testing.T) {
	cases := []struct {
		mode model.AccessMode
		want bool
	}{
		{model.ModeUnknown, true},
		{model.ModeRead, true},
		{model.ModeWrite, true},
		{model.ModeReadWrite, true},
		{"", false},
		{"READ", false},
		{"read_write", false},
		{" read ", false},
	}
	for _, tc := range cases {
		if got := tc.mode.Valid(); got != tc.want {
			t.Errorf("AccessMode(%q).Valid() = %v, want %v", tc.mode, got, tc.want)
		}
	}
}

func TestConfidenceValidTableCoverage(t *testing.T) {
	cases := []struct {
		conf model.Confidence
		want bool
	}{
		{model.ConfidenceAttributed, true},
		{model.ConfidenceApproximate, true},
		{"", false},
		{"ATTRIBUTED", false},
		{"inferred", false},
	}
	for _, tc := range cases {
		if got := tc.conf.Valid(); got != tc.want {
			t.Errorf("Confidence(%q).Valid() = %v, want %v", tc.conf, got, tc.want)
		}
	}
}

func TestCostProvenanceValidTableCoverage(t *testing.T) {
	cases := []struct {
		prov model.CostProvenance
		want bool
	}{
		{model.ProvenanceEstimated, true},
		{model.ProvenanceBilled, true},
		{"", false},
		{"BILLED", false},
		{"invoiced", false},
	}
	for _, tc := range cases {
		if got := tc.prov.Valid(); got != tc.want {
			t.Errorf("CostProvenance(%q).Valid() = %v, want %v", tc.prov, got, tc.want)
		}
	}
}

func TestGatewayValidTableCoverage(t *testing.T) {
	cases := []struct {
		gw   model.Gateway
		want bool
	}{
		{model.GatewayDirect, true},
		{model.GatewayBedrockMantle, true},
		{model.GatewayBedrockLegacy, true},
		{model.GatewayVertex, true},
		{model.GatewayFoundry, true},
		{model.GatewayClaudePlatformAWS, true},
		{"", false},
		{"DIRECT", false},
		{"bedrock", false},
		{"custom-gateway", false},
	}
	for _, tc := range cases {
		if got := tc.gw.Valid(); got != tc.want {
			t.Errorf("Gateway(%q).Valid() = %v, want %v", tc.gw, got, tc.want)
		}
	}
}

func TestSeverityValidAndAtLeastMatrixCoverage(t *testing.T) {
	ordered := []model.Severity{
		model.SeverityInfo,
		model.SeverityLow,
		model.SeverityMedium,
		model.SeverityHigh,
		model.SeverityCritical,
	}

	for _, s := range ordered {
		if !s.Valid() {
			t.Errorf("Severity(%q).Valid() = false, want true", s)
		}
	}
	for _, bad := range []model.Severity{"", "INFO", "warn", "fatal"} {
		if bad.Valid() {
			t.Errorf("Severity(%q).Valid() = true, want false", bad)
		}
	}

	for i, s := range ordered {
		for j, floor := range ordered {
			want := i >= j
			if got := s.AtLeast(floor); got != want {
				t.Errorf("%q.AtLeast(%q) = %v, want %v", s, floor, got, want)
			}
		}
		if s.AtLeast(model.Severity("unknown")) {
			t.Errorf("%q.AtLeast(unknown) = true, want false", s)
		}
		if s.AtLeast(model.Severity("")) {
			t.Errorf("%q.AtLeast(empty) = true, want false", s)
		}
		if model.Severity("unknown").AtLeast(s) {
			t.Errorf("unknown.AtLeast(%q) = true, want false", s)
		}
	}
	if model.Severity("unknown").AtLeast(model.Severity("unknown")) {
		t.Errorf("unknown.AtLeast(unknown) = true, want false")
	}
}

func TestSignalSourceConstantsCoverage(t *testing.T) {
	all := []model.SignalSource{
		model.SignalOTEL,
		model.SignalMCPAnnotation,
		model.SignalPGAudit,
		model.SignalCloudTrail,
		model.SignalEBPF,
		model.SignalPolicy,
		model.SignalA2A,
		model.SignalConfig,
		model.SignalCMA,
		model.SignalScopedGrant,
		model.SignalGitHub,
		model.SignalGitLab,
		model.SignalAgentCore,
		model.SignalCoT,
		model.SignalSessionLaunch,
	}
	seen := make(map[model.SignalSource]struct{}, len(all))
	for _, s := range all {
		if s == "" {
			t.Errorf("SignalSource constant must not be empty")
		}
		if _, dup := seen[s]; dup {
			t.Errorf("duplicate SignalSource constant %q", s)
		}
		seen[s] = struct{}{}
	}
}
