//go:build !enterprise || !addon_ids

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claudewif

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
)

func TestSourceUnavailableWIFMethodsCoverage(t *testing.T) {
	src := New()
	desc := src.Descriptor()
	if desc.Name != Name {
		t.Fatalf("Descriptor().Name = %q, want %q", desc.Name, Name)
	}
	if desc.Version != "0.1.0" || desc.APIVersion != sdk.APIVersion || desc.Type != sdk.TypeSource {
		t.Fatalf("unexpected Descriptor metadata: %+v", desc)
	}
	if desc.Title == "" || desc.Description == "" {
		t.Fatalf("Descriptor title/description must be populated: %+v", desc)
	}

	ctx := context.Background()
	if err := src.Open(ctx, sdk.Config{}); !errors.Is(err, errRosterUnavailable) {
		t.Fatalf("Open() = %v, want errRosterUnavailable", err)
	}
	if err := src.Gather(ctx, nil); !errors.Is(err, errRosterUnavailable) {
		t.Fatalf("Gather() = %v, want errRosterUnavailable", err)
	}
	if err := src.Close(ctx); err != nil {
		t.Fatalf("Close() = %v, want nil", err)
	}
	if graph, err := src.Snapshot(ctx); !errors.Is(err, errRosterUnavailable) || len(graph.Identities) != 0 {
		t.Fatalf("Snapshot() = (%+v, %v), want empty graph and errRosterUnavailable", graph, err)
	}
	if g, err := src.ReconciledWIFGraph(ctx); !errors.Is(err, errRosterUnavailable) || len(g.Issuers) != 0 || len(g.Rules) != 0 || len(g.ServiceAccounts) != 0 {
		t.Fatalf("ReconciledWIFGraph() = (%+v, %v), want empty graph and errRosterUnavailable", g, err)
	}

	g := src.WIFGraph()
	if g.Reconciliation == nil {
		t.Fatal("WIFGraph().Reconciliation = nil, want unavailable reconciliation")
	}
	if g.Reconciliation.Reconciled {
		t.Fatal("WIFGraph().Reconciliation.Reconciled = true, want false")
	}
	if g.Reconciliation.Unavailable != errRosterUnavailable.Error() {
		t.Fatalf("WIFGraph().Reconciliation.Unavailable = %q, want %q", g.Reconciliation.Unavailable, errRosterUnavailable.Error())
	}
	if params := src.FederationExchangeParams(); params != nil {
		t.Fatalf("FederationExchangeParams() = %+v, want nil", params)
	}
}

func TestWIFGraphJSONRoundTripCoverage(t *testing.T) {
	in := WIFGraph{
		Issuers: []WIFIssuer{
			{
				ID:               prefixIssuer + "01",
				IssuerURL:        "https://idp.example.com",
				JWKSMode:         "discovery",
				CACertConfigured: true,
				Source:           "both",
			},
		},
		Rules: []WIFRule{
			{
				RuleID:                 prefixRule + "01",
				IssuerID:               prefixIssuer + "01",
				ServiceAccountID:       prefixServiceAccount + "01",
				ServiceAccountName:     "ci-runner",
				OAuthScope:             scopeWorkspaceDeveloper,
				WorkspaceID:            prefixWorkspace + "01",
				SubjectPrefix:          "repo:acme/",
				Audience:               "https://api.anthropic.com",
				Claims:                 map[string]string{"env": "prod"},
				CELCondition:           "claims.env == 'prod'",
				TokenLifetimeSeconds:   3600,
				JWKSMode:               "inline",
				CACertConfigured:       false,
				AppliesToAllWorkspaces: true,
				WorkspaceIDs:           []string{workspaceDefault, prefixWorkspace + "01"},
				Source:                 "live",
			},
		},
		ServiceAccounts: []WIFServiceAccount{
			{
				ID:               prefixServiceAccount + "01",
				Name:             "ci-runner",
				WorkspaceID:      prefixWorkspace + "01",
				OAuthScope:       scopeManageTunnels,
				IssuerID:         prefixIssuer + "01",
				RuleID:           prefixRule + "01",
				OrganizationRole: "developer",
				Source:           "declared",
			},
		},
		KeyShadow: &WIFKeyShadow{
			Present: true,
			Var:     "ANTHROPIC_API_KEY",
		},
		Reconciliation: &WIFReconciliation{
			Reconciled: true,
			ObservedAt: "2026-10-09T12:00:00Z",
		},
	}

	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("Marshal(WIFGraph): %v", err)
	}
	var out WIFGraph
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("Unmarshal(WIFGraph): %v", err)
	}
	if len(out.Issuers) != 1 || out.Issuers[0] != in.Issuers[0] {
		t.Fatalf("Issuers round-trip mismatch: got %+v, want %+v", out.Issuers, in.Issuers)
	}
	if len(out.Rules) != 1 || out.Rules[0].RuleID != in.Rules[0].RuleID || out.Rules[0].Claims["env"] != "prod" || len(out.Rules[0].WorkspaceIDs) != 2 || !out.Rules[0].AppliesToAllWorkspaces {
		t.Fatalf("Rules round-trip mismatch: got %+v, want %+v", out.Rules, in.Rules)
	}
	if len(out.ServiceAccounts) != 1 || out.ServiceAccounts[0] != in.ServiceAccounts[0] {
		t.Fatalf("ServiceAccounts round-trip mismatch: got %+v, want %+v", out.ServiceAccounts, in.ServiceAccounts)
	}
	if out.KeyShadow == nil || *out.KeyShadow != *in.KeyShadow {
		t.Fatalf("KeyShadow round-trip mismatch: got %+v, want %+v", out.KeyShadow, in.KeyShadow)
	}
	if out.Reconciliation == nil || *out.Reconciliation != *in.Reconciliation {
		t.Fatalf("Reconciliation round-trip mismatch: got %+v, want %+v", out.Reconciliation, in.Reconciliation)
	}

	minimalRaw, err := json.Marshal(WIFGraph{})
	if err != nil {
		t.Fatalf("Marshal(minimal WIFGraph): %v", err)
	}
	if strings.Contains(string(minimalRaw), "key_shadow") || strings.Contains(string(minimalRaw), "reconciliation") {
		t.Fatalf("omitempty failed on minimal WIFGraph: %s", minimalRaw)
	}
}

func TestMintedTokenExpiryAndOATPrefixCoverage(t *testing.T) {
	base := time.Date(2026, 10, 9, 8, 30, 0, 0, time.UTC)
	cases := []struct {
		name      string
		expiresIn int
		want      time.Time
	}{
		{"zero lifetime", 0, base},
		{"positive lifetime", 900, base.Add(15 * time.Minute)},
		{"negative lifetime", -30, base.Add(-30 * time.Second)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tok := MintedToken{
				ObtainedAt:     base,
				ExpiresIn:      tc.expiresIn,
				TokenType:      "Bearer",
				Scope:          scopeWorkspaceDeveloper,
				rule:           prefixRule + "abc",
				org:            "org-123",
				serviceAccount: prefixServiceAccount + "abc",
				workspace:      workspaceDefault,
			}
			if got := tok.ExpiresAt(); !got.Equal(tc.want) {
				t.Fatalf("ExpiresAt() = %v, want %v", got, tc.want)
			}
			audit := tok.Audit()
			if !audit.ExpiresAt.Equal(tc.want) {
				t.Fatalf("Audit().ExpiresAt = %v, want %v", audit.ExpiresAt, tc.want)
			}
		})
	}

	prefixCases := []struct {
		tok  string
		want bool
	}{
		{"", false},
		{"sk-" + "ant-oat", true},
		{"sk-" + "ant-" + "oat01-example", true},
		{"sk-" + "ant-" + "api03-example", false},
		{"SK-ANT-OAT01", false},
	}
	for _, tc := range prefixCases {
		if got := hasOATPrefix(tc.tok); got != tc.want {
			t.Errorf("hasOATPrefix(%q) = %v, want %v", tc.tok, got, tc.want)
		}
	}
}

func TestCommonConstantsAndAPIKeyJSONCoverage(t *testing.T) {
	if Name != "olivares.claude-wif" {
		t.Fatalf("Name = %q, want olivares.claude-wif", Name)
	}
	if defaultBaseURL != "https://api.anthropic.com" || defaultAnthropicVersion != "2023-06-01" {
		t.Fatalf("unexpected API defaults: url=%q version=%q", defaultBaseURL, defaultAnthropicVersion)
	}
	if kindAPIKey != "api_key" || kindServiceAccount != "service_account" || pathAPIKeys != "/v1/organizations/api_keys" {
		t.Fatalf("unexpected common constants: %q %q %q", kindAPIKey, kindServiceAccount, pathAPIKeys)
	}

	row := apiKey{
		ID:             "apikey_01",
		Name:           "ci-key",
		WorkspaceID:    prefixWorkspace + "01",
		Status:         "active",
		PartialKeyHint: "sk-ant-...ab",
		CreatedAt:      "2026-10-09T00:00:00Z",
	}
	raw, err := json.Marshal(row)
	if err != nil {
		t.Fatalf("Marshal(apiKey): %v", err)
	}
	var decoded apiKey
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("Unmarshal(apiKey): %v", err)
	}
	if decoded != row {
		t.Fatalf("apiKey round-trip mismatch: got %+v, want %+v", decoded, row)
	}
}
