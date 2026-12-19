// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package interop

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestVerificationConstantsDistinctAndNonEmptyP69(t *testing.T) {
	t.Parallel()

	levels := []string{
		VerificationFixtureOnly,
		VerificationConformanceDefined,
		VerificationContinuouslyVerified,
	}
	seen := make(map[string]bool, len(levels))
	for _, level := range levels {
		if strings.TrimSpace(level) == "" {
			t.Fatal("verification level constant must not be empty")
		}
		if level != strings.ToLower(level) {
			t.Errorf("verification level %q must be lowercase", level)
		}
		if seen[level] {
			t.Errorf("duplicate verification level constant %q", level)
		}
		seen[level] = true
	}

	m, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	for _, level := range levels {
		if desc, ok := m.Policy.Badges[level]; !ok || strings.TrimSpace(desc) == "" {
			t.Errorf("policy.badges missing non-empty description for %q", level)
		}
	}
}

func TestLoadEmbeddedMatrixUniqueConnectorsAndNonEmptyMetadataP69(t *testing.T) {
	t.Parallel()

	m, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(m.Entries) == 0 {
		t.Fatal("embedded matrix must contain at least one entry")
	}

	seen := make(map[string]bool, len(m.Entries))
	for _, e := range m.Entries {
		if strings.TrimSpace(e.Connector) == "" {
			t.Fatal("matrix entry has empty connector name")
		}
		if seen[e.Connector] {
			t.Errorf("duplicate connector %q in embedded matrix", e.Connector)
		}
		seen[e.Connector] = true

		if strings.TrimSpace(e.Surface) == "" {
			t.Errorf("connector %q has empty surface", e.Connector)
		}
		if strings.TrimSpace(e.Vendor) == "" {
			t.Errorf("connector %q has empty vendor", e.Connector)
		}
		if strings.TrimSpace(e.APIVersion) == "" {
			t.Errorf("connector %q has empty api_version", e.Connector)
		}
		if strings.TrimSpace(e.Tier) == "" {
			t.Errorf("connector %q has empty tier", e.Connector)
		}
		if strings.TrimSpace(e.CloudLimits) == "" {
			t.Errorf("connector %q has empty cloud_limits", e.Connector)
		}
		if len(e.AuthModes) == 0 {
			t.Errorf("connector %q must declare at least one auth mode", e.Connector)
		}
		for _, mode := range e.AuthModes {
			if strings.TrimSpace(mode) == "" {
				t.Errorf("connector %q has blank auth mode", e.Connector)
			}
		}
	}
}

func TestLoadEmbeddedConformanceEntriesHaveEnvAndJobP69(t *testing.T) {
	t.Parallel()

	m, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	byName := make(map[string]Entry, len(m.Entries))
	for _, e := range m.Entries {
		byName[e.Connector] = e
		if RequiresConformanceJob(e.Verification) {
			if e.Conformance == nil {
				t.Errorf("connector %q requires conformance metadata", e.Connector)
				continue
			}
			if !strings.Contains(e.Conformance.Job, "-tags integration") {
				t.Errorf("connector %q conformance job %q must carry -tags integration", e.Connector, e.Conformance.Job)
			}
			for _, envVar := range e.Conformance.Env {
				if strings.TrimSpace(envVar) == "" || envVar != strings.ToUpper(envVar) {
					t.Errorf("connector %q has invalid conformance env var %q", e.Connector, envVar)
				}
			}
		}
	}

	for _, required := range []string{"a2a", "mcp", "slack"} {
		if _, ok := byName[required]; !ok {
			t.Errorf("expected embedded matrix to declare connector %q", required)
		}
	}
}

func TestLoadEmbeddedPolicyPostureP69(t *testing.T) {
	t.Parallel()

	m, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if strings.TrimSpace(m.Note) == "" {
		t.Error("embedded matrix Note must not be empty")
	}
	if m.Policy.DeprecationSLADays <= 0 {
		t.Errorf("Policy.DeprecationSLADays = %d, want > 0", m.Policy.DeprecationSLADays)
	}
	if strings.TrimSpace(m.Policy.Breakage) == "" {
		t.Error("Policy.Breakage must not be empty")
	}
	if len(m.Policy.Badges) < 3 {
		t.Errorf("Policy.Badges len = %d, want >= 3", len(m.Policy.Badges))
	}
}

func TestEntryJSONUnmarshalPartialAndNullFieldsP69(t *testing.T) {
	t.Parallel()

	rawNull := `{
		"connector": "fixture-only-conn",
		"surface": "test surface",
		"vendor": "test vendor",
		"api_version": "v1",
		"auth_modes": ["token"],
		"cloud_limits": "none",
		"tier": "tier2",
		"verification": "fixture-only",
		"conformance": null,
		"last_verified": null
	}`
	var eNull Entry
	if err := json.Unmarshal([]byte(rawNull), &eNull); err != nil {
		t.Fatalf("Unmarshal null fields: %v", err)
	}
	if eNull.Conformance != nil {
		t.Fatalf("expected nil Conformance, got %+v", eNull.Conformance)
	}
	if eNull.LastVerified != nil {
		t.Fatalf("expected nil LastVerified, got %q", *eNull.LastVerified)
	}
	if RequiresConformanceJob(eNull.Verification) {
		t.Fatalf("fixture-only entry must not require conformance job")
	}

	rawVerified := `{
		"connector": "live-conn",
		"verification": "continuously-verified",
		"conformance": {
			"type": "reference-server",
			"env": ["TEST_CONFORMANCE_URL"],
			"job": "go test -tags integration ./connectors/example"
		},
		"last_verified": "2026-12-01"
	}`
	var eVerified Entry
	if err := json.Unmarshal([]byte(rawVerified), &eVerified); err != nil {
		t.Fatalf("Unmarshal verified fields: %v", err)
	}
	if eVerified.Conformance == nil || eVerified.Conformance.Type != "reference-server" {
		t.Fatalf("unexpected Conformance: %+v", eVerified.Conformance)
	}
	if len(eVerified.Conformance.Env) != 1 || eVerified.Conformance.Env[0] != "TEST_CONFORMANCE_URL" {
		t.Fatalf("unexpected Conformance.Env: %+v", eVerified.Conformance.Env)
	}
	if eVerified.LastVerified == nil || *eVerified.LastVerified != "2026-12-01" {
		t.Fatalf("unexpected LastVerified: %v", eVerified.LastVerified)
	}
	if !RequiresConformanceJob(eVerified.Verification) {
		t.Fatal("continuously-verified entry must require conformance job")
	}
}
