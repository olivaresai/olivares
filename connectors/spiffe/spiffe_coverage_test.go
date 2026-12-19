// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package spiffe

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
)

func TestSourceLifecycleAndDescriptorCoverage(t *testing.T) {
	src := New()
	desc := src.Descriptor()
	if desc.Name != Name {
		t.Errorf("Descriptor.Name = %q, want %q", desc.Name, Name)
	}
	if desc.Type != sdk.TypeSource || desc.APIVersion != sdk.APIVersion {
		t.Errorf("unexpected descriptor metadata: %+v", desc)
	}
	if len(desc.ConfigFields) < 8 {
		t.Errorf("expected at least 8 config fields, got %d", len(desc.ConfigFields))
	}

	cfg := sdk.Config{Settings: map[string]string{
		"entries_file": " /var/lib/spire/entries.json ",
		"entries_url":  " https://spire.example/entries.json ",
		"trust_domain": " spiffe://corp.example/ns/default ",
	}}
	if err := src.Open(context.Background(), cfg); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if src.entriesFile != "/var/lib/spire/entries.json" {
		t.Errorf("entriesFile = %q", src.entriesFile)
	}
	if src.entriesURL != "https://spire.example/entries.json" {
		t.Errorf("entriesURL = %q", src.entriesURL)
	}
	if src.trustDomain != "corp.example" {
		t.Errorf("trustDomain = %q, want corp.example", src.trustDomain)
	}
	if err := src.Gather(context.Background(), nil); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if err := src.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	if src.clock().IsZero() {
		t.Error("default clock returned zero time")
	}
	fixed := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	src.now = func() time.Time { return fixed }
	if !src.clock().Equal(fixed) {
		t.Errorf("injected clock = %v, want %v", src.clock(), fixed)
	}
}

func TestNormalizeTrustDomainCoverage(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"   ", ""},
		{"corp.example", "corp.example"},
		{"  corp.example  ", "corp.example"},
		{"spiffe://corp.example", "corp.example"},
		{"spiffe://corp.example/ns/prod/sa/api", "corp.example"},
		{"corp.example/workload", "corp.example"},
	}
	for _, tc := range cases {
		if got := normalizeTrustDomain(tc.in); got != tc.want {
			t.Errorf("normalizeTrustDomain(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestParseFederationsCoverage(t *testing.T) {
	got, err := parseFederations("   ")
	if err != nil || got != nil {
		t.Fatalf("blank input: got=%+v err=%v", got, err)
	}

	raw := `[{"trust_domain":"partner.example","bundle_endpoint_url":"https://spire.partner.example/bundle","profile":"https_spiffe","endpoint_spiffe_id":"spiffe://partner.example/bundle-endpoint"}]`
	got, err = parseFederations(raw)
	if err != nil {
		t.Fatalf("valid input: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("len = %d, want 1", len(got))
	}
	if got[0].TrustDomain != "partner.example" ||
		got[0].BundleEndpointURL != "https://spire.partner.example/bundle" ||
		got[0].Profile != "https_spiffe" ||
		got[0].EndpointSpiffeID != "spiffe://partner.example/bundle-endpoint" {
		t.Errorf("unexpected federation: %+v", got[0])
	}

	if _, err := parseFederations("{bad"); err == nil {
		t.Error("expected error for malformed svid_federation JSON")
	}
}

func TestParseInlineBundlesCoverage(t *testing.T) {
	got, err := parseInlineBundles("")
	if err != nil || got != nil {
		t.Fatalf("blank input: got=%+v err=%v", got, err)
	}

	raw := `{"partner.example":{"keys":[]}}`
	got, err = parseInlineBundles(raw)
	if err != nil {
		t.Fatalf("valid input: %v", err)
	}
	if got["partner.example"] != `{"keys":[]}` {
		t.Errorf("bundle = %q, want %q", got["partner.example"], `{"keys":[]}`)
	}

	if _, err := parseInlineBundles("[not-an-object]"); err == nil {
		t.Error("expected error for malformed svid_bundles JSON")
	}
}

func TestNewVerifierFromConfigOfflineAndErrorsCoverage(t *testing.T) {
	v, err := NewVerifierFromConfig(sdk.Config{}, nil)
	if err != nil || v != nil {
		t.Fatalf("offline config: v=%v err=%v, want (nil, nil)", v, err)
	}

	if _, err := NewVerifierFromConfig(sdk.Config{Settings: map[string]string{
		"svid_federation": "{bad",
	}}, nil); err == nil {
		t.Error("expected error for malformed svid_federation")
	}

	if _, err := NewVerifierFromConfig(sdk.Config{Settings: map[string]string{
		"svid_bundles": "{bad",
	}}, nil); err == nil {
		t.Error("expected error for malformed svid_bundles")
	}
}

func TestEmergentIdentitySeamCoverage(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		seam := EmergentIdentity(enabled)
		tok, err := seam.PresentWorkloadIdentity(context.Background(), "https://api.anthropic.com")
		if tok != "" {
			t.Errorf("enabled=%v token = %q, want empty", enabled, tok)
		}
		if !errors.Is(err, ErrEmergentIdentityDisabled) {
			t.Errorf("enabled=%v err = %v, want ErrEmergentIdentityDisabled", enabled, err)
		}
	}
}
