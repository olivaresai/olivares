// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claudewif

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestMintedTokenExpiresAtAndAuditP39(t *testing.T) {
	base := time.Date(2026, 7, 20, 12, 0, 0, 0, time.UTC)

	cases := []struct {
		name      string
		expiresIn int
		want      time.Time
	}{
		{"zero lifetime", 0, base},
		{"five minutes", 300, base.Add(5 * time.Minute)},
		{"one hour", 3600, base.Add(time.Hour)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tok := MintedToken{
				AccessToken:    "sk-" + "ant-" + "oat01-never-log-this-value",
				TokenType:      "Bearer",
				Scope:          scopeWorkspaceDeveloper,
				ExpiresIn:      tc.expiresIn,
				ObtainedAt:     base,
				rule:           "fdrl_01abc",
				org:            "org-uuid-123",
				serviceAccount: "svac_01def",
				workspace:      "wrkspc_01ghi",
			}

			if got := tok.ExpiresAt(); !got.Equal(tc.want) {
				t.Fatalf("ExpiresAt() = %v, want %v", got, tc.want)
			}

			audit := tok.Audit()
			if audit.FederationRuleID != "fdrl_01abc" ||
				audit.OrganizationID != "org-uuid-123" ||
				audit.ServiceAccountID != "svac_01def" ||
				audit.WorkspaceID != "wrkspc_01ghi" ||
				audit.Scope != scopeWorkspaceDeveloper ||
				audit.TokenType != "Bearer" ||
				!audit.ExpiresAt.Equal(tc.want) {
				t.Fatalf("Audit() = %+v, unexpected fields", audit)
			}
			if strings.Contains(fmt.Sprintf("%+v", audit), tok.AccessToken) {
				t.Fatal("Audit() must never expose AccessToken")
			}
		})
	}
}

func TestHasOATPrefixP39(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"sk-" + "ant-oat", true},
		{"sk-" + "ant-" + "oat01-sample", true},
		{"sk-" + "ant-" + "api03-sample", false},
		{"SK-ANT-OAT01-sample", false},
		{" sk-" + "ant-" + "oat01-sample", false},
		{"", false},
	}

	for _, tc := range cases {
		if got := hasOATPrefix(tc.in); got != tc.want {
			t.Errorf("hasOATPrefix(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestWIFGraphJSONOmitEmptyAndRoundTripP39(t *testing.T) {
	emptyBytes, err := json.Marshal(WIFGraph{})
	if err != nil {
		t.Fatalf("Marshal(empty WIFGraph): %v", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(emptyBytes, &raw); err != nil {
		t.Fatalf("Unmarshal(empty WIFGraph): %v", err)
	}
	if _, ok := raw["key_shadow"]; ok {
		t.Errorf("empty WIFGraph should omit key_shadow: %s", emptyBytes)
	}
	if _, ok := raw["reconciliation"]; ok {
		t.Errorf("empty WIFGraph should omit reconciliation: %s", emptyBytes)
	}

	in := WIFGraph{
		Issuers: []WIFIssuer{
			{
				ID:               "fdis_01",
				IssuerURL:        "https://token.actions.githubusercontent.com",
				JWKSMode:         "oidc",
				CACertConfigured: true,
				Source:           "both",
			},
		},
		Rules: []WIFRule{
			{
				RuleID:                 "fdrl_01",
				IssuerID:               "fdis_01",
				ServiceAccountID:       "svac_01",
				ServiceAccountName:     "ci-runner",
				OAuthScope:             scopeWorkspaceDeveloper,
				WorkspaceID:            "wrkspc_01",
				SubjectPrefix:          "repo:olivaresai/",
				Audience:               "https://api.anthropic.com",
				Claims:                 map[string]string{"repository_owner": "olivaresai"},
				CELCondition:           "claims.ref == 'refs/heads/main'",
				TokenLifetimeSeconds:   900,
				JWKSMode:               "oidc",
				CACertConfigured:       false,
				AppliesToAllWorkspaces: true,
				WorkspaceIDs:           []string{"wrkspc_01", "default"},
				Source:                 "live",
			},
		},
		ServiceAccounts: []WIFServiceAccount{
			{
				ID:               "svac_01",
				Name:             "ci-runner",
				WorkspaceID:      "wrkspc_01",
				OAuthScope:       scopeWorkspaceDeveloper,
				IssuerID:         "fdis_01",
				RuleID:           "fdrl_01",
				OrganizationRole: "developer",
				Source:           "both",
			},
		},
		KeyShadow: &WIFKeyShadow{
			Present: true,
			Var:     "ANTHROPIC_API_KEY",
		},
		Reconciliation: &WIFReconciliation{
			Reconciled: true,
			ObservedAt: "2026-07-20T12:00:00Z",
		},
	}

	b, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("Marshal(populated WIFGraph): %v", err)
	}
	var out WIFGraph
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("Unmarshal(populated WIFGraph): %v", err)
	}
	if !reflect.DeepEqual(out, in) {
		t.Fatalf("WIFGraph JSON round-trip mismatch:\n got  %+v\n want %+v", out, in)
	}
}

func TestCommonConstantsAndAPIKeyJSONP39(t *testing.T) {
	if Name != "olivares.claude-wif" {
		t.Errorf("Name = %q", Name)
	}
	if prefixIssuer != "fdis_" || prefixRule != "fdrl_" || prefixServiceAccount != "svac_" || prefixWorkspace != "wrkspc_" || workspaceDefault != "default" {
		t.Errorf("unexpected WIF id prefixes")
	}
	if scopeWorkspaceDeveloper != "workspace:developer" || scopeManageTunnels != "org:manage_tunnels" {
		t.Errorf("unexpected WIF scopes")
	}
	if defaultBaseURL != "https://api.anthropic.com" || defaultAnthropicVersion != "2023-06-01" {
		t.Errorf("unexpected defaults")
	}
	if pathAPIKeys != "/v1/organizations/api_keys" || kindAPIKey != "api_key" || kindServiceAccount != "service_account" {
		t.Errorf("unexpected path/kind constants")
	}

	raw := `{"id":"apikey_01","name":"ci","workspace_id":"wrkspc_01","status":"active","partial_key_hint":"sk-` + `ant-api03-...abcd","created_at":"2026-07-01T00:00:00Z"}`
	var k apiKey
	if err := json.Unmarshal([]byte(raw), &k); err != nil {
		t.Fatalf("Unmarshal(apiKey): %v", err)
	}
	if k.ID != "apikey_01" || k.Name != "ci" || k.WorkspaceID != "wrkspc_01" || k.Status != "active" || k.PartialKeyHint != "sk-"+"ant-"+"api03-...abcd" || k.CreatedAt != "2026-07-01T00:00:00Z" {
		t.Fatalf("apiKey = %+v", k)
	}
}
