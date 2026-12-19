// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package a2a

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

func TestInteractionEdgeAndTrustFindingP53(t *testing.T) {
	at := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	spec := interactionSpec{
		From:  "agent-caller",
		To:    "agent-remote",
		Skill: "summarize",
	}

	trustedEdge := interactionEdge(spec, trustVerified, at)
	if trustedEdge.Confidence != model.ConfidenceAttributed {
		t.Fatalf("trusted confidence = %q, want %q", trustedEdge.Confidence, model.ConfidenceAttributed)
	}
	if trustedEdge.OriginKind != originAgent || trustedEdge.ResourceKind != resourceAgent {
		t.Fatalf("unexpected kinds: origin=%q resource=%q", trustedEdge.OriginKind, trustedEdge.ResourceKind)
	}
	if trustedEdge.Mode != model.ModeUnknown || trustedEdge.Source != model.SignalA2A || trustedEdge.ToolRef != "summarize" {
		t.Fatalf("unexpected edge fields: %+v", trustedEdge)
	}

	for _, lvl := range []trustLevel{trustSelfAsserted, trustUnsigned, trustUnverified} {
		edge := interactionEdge(spec, lvl, at)
		if edge.Confidence != model.ConfidenceApproximate {
			t.Fatalf("level %q confidence = %q, want %q", lvl, edge.Confidence, model.ConfidenceApproximate)
		}
	}

	trustCases := []struct {
		lvl      trustLevel
		wantSev  model.Severity
		titleSub string
	}{
		{trustVerified, model.SeverityInfo, "verified"},
		{trustSelfAsserted, model.SeverityLow, "self-asserted jku"},
		{trustUnsigned, model.SeverityLow, "UNSIGNED"},
		{trustUnverified, model.SeverityMedium, "could NOT be verified"},
	}
	for _, tc := range trustCases {
		f := trustFinding("agent-a", tc.lvl, "reason", at)
		if f.Kind != findingTrust || f.Severity != tc.wantSev || !strings.Contains(f.Title, tc.titleSub) {
			t.Fatalf("trustFinding(%q) = %+v, want sev=%q title~=%q", tc.lvl, f, tc.wantSev, tc.titleSub)
		}
		if f.DetailHash == "" || !f.OccurredAt.Equal(at) {
			t.Fatalf("trustFinding(%q) missing hash or timestamp: %+v", tc.lvl, f)
		}
	}
}

func TestOAuthHygieneFindingP53(t *testing.T) {
	at := time.Date(2026, 7, 1, 13, 0, 0, 0, time.UTC)

	cleanCard := AgentCard{
		SecuritySchemes: map[string]securityScheme{
			"api": {APIKey: &apiKeyScheme{}},
			"oauth": {
				OAuth2: &oauth2Scheme{
					Flows:             &oauthFlows{AuthorizationCode: &authorizationCodeFlow{PKCERequired: true}},
					OAuth2MetadataURL: "https://idp.example.com/.well-known/oauth-authorization-server",
				},
			},
		},
	}
	if _, ok := oauthHygieneFinding("agent-clean", cleanCard, at); ok {
		t.Fatalf("expected clean card to produce no OAuth hygiene finding")
	}

	pkceOnlyCard := AgentCard{
		SecuritySchemes: map[string]securityScheme{
			"oidc": {
				OAuth2: &oauth2Scheme{
					Flows: &oauthFlows{AuthorizationCode: &authorizationCodeFlow{PKCERequired: false}},
				},
			},
		},
	}
	f, ok := oauthHygieneFinding("agent-pkce", pkceOnlyCard, at)
	if !ok {
		t.Fatalf("expected finding for pkceRequired=false")
	}
	if f.Severity != model.SeverityInfo || !strings.Contains(f.Title, "oidc:pkce-not-required") {
		t.Fatalf("unexpected pkce finding: %+v", f)
	}

	rawObj := json.RawMessage(`{}`)
	weakCard := AgentCard{
		SecuritySchemes: map[string]securityScheme{
			"z_scheme": {
				OAuth2: &oauth2Scheme{
					Flows:             &oauthFlows{Implicit: &rawObj, Password: &rawObj},
					OAuth2MetadataURL: "http://insecure.example.com/meta",
				},
			},
			"a_scheme": {
				OAuth2: &oauth2Scheme{
					Flows: &oauthFlows{AuthorizationCode: &authorizationCodeFlow{PKCERequired: false}},
				},
			},
		},
	}
	f, ok = oauthHygieneFinding("agent-weak", weakCard, at)
	if !ok {
		t.Fatalf("expected finding for deprecated OAuth flows")
	}
	if f.Kind != findingOAuthHygiene || f.Severity != model.SeverityLow {
		t.Fatalf("got kind=%q sev=%q, want %q / %q", f.Kind, f.Severity, findingOAuthHygiene, model.SeverityLow)
	}
	for _, want := range []string{
		"a_scheme:pkce-not-required",
		"z_scheme:implicit-flow(deprecated)",
		"z_scheme:oauth2-metadata-not-https",
		"z_scheme:password-flow(deprecated)",
	} {
		if !strings.Contains(f.Title, want) {
			t.Fatalf("title %q missing %q", f.Title, want)
		}
	}
}

func TestCapabilityFindingAndSchemeTypesP53(t *testing.T) {
	at := time.Date(2026, 7, 1, 14, 0, 0, 0, time.UTC)

	if _, ok := capabilityFinding("agent-empty", AgentCard{}, trustVerified, at); ok {
		t.Fatalf("expected empty card to return ok=false")
	}

	card := AgentCard{
		ProtocolVersion: "1.0",
		Skills: []AgentSkill{
			{ID: "search", Name: "Search"},
			{ID: "", Name: "fallback-name"},
		},
		Capabilities: &AgentCapabilities{
			Streaming:         true,
			PushNotifications: true,
			ExtendedAgentCard: true,
			Extensions:        []agentExtension{{URI: "urn:ext:audit", Required: true}},
		},
		SecuritySchemes: map[string]securityScheme{
			"s1": {APIKey: &apiKeyScheme{}},
			"s2": {HTTPAuth: &httpAuthScheme{Scheme: "Bearer"}},
			"s3": {MutualTLS: &mtlsScheme{}},
			"s4": {Type: "customLegacy"},
			"s5": {},
		},
	}

	fVerified, ok := capabilityFinding("agent-x", card, trustVerified, at)
	if !ok || fVerified.Kind != findingCapability || !strings.Contains(fVerified.Title, "(verified): 2 skill(s)") {
		t.Fatalf("unexpected verified capability finding: ok=%v %+v", ok, fVerified)
	}
	if !strings.Contains(fVerified.Title, "streaming") || !strings.Contains(fVerified.Title, "ext:urn:ext:audit(required)") {
		t.Fatalf("verified capability title missing capabilities: %q", fVerified.Title)
	}

	fUntrusted, ok := capabilityFinding("agent-x", card, trustUnsigned, at)
	if !ok || !strings.Contains(fUntrusted.Title, "self-claimed (UNTRUSTED)") {
		t.Fatalf("unexpected untrusted capability finding: ok=%v %+v", ok, fUntrusted)
	}

	schemes := schemeTypes(card)
	wantSchemes := []string{"apiKey", "http", "mutualTLS", "other:customLegacy"}
	if len(schemes) != len(wantSchemes) {
		t.Fatalf("schemeTypes = %v, want %v", schemes, wantSchemes)
	}
	for i := range wantSchemes {
		if schemes[i] != wantSchemes[i] {
			t.Fatalf("schemeTypes[%d] = %q, want %q", i, schemes[i], wantSchemes[i])
		}
	}
	if got := schemeTypes(AgentCard{}); got != nil {
		t.Fatalf("schemeTypes(empty) = %v, want nil", got)
	}
}

func TestAgentFindingsDiscoveryAndTaskStateFindingP53(t *testing.T) {
	at := time.Date(2026, 7, 1, 15, 0, 0, 0, time.UTC)

	rawObj := json.RawMessage(`{}`)
	fullCard := AgentCard{
		Skills: []AgentSkill{{ID: "s1"}},
		SecuritySchemes: map[string]securityScheme{
			"oauth": {
				OAuth2: &oauth2Scheme{Flows: &oauthFlows{Implicit: &rawObj}},
			},
		},
	}
	findings := agentFindings("agent-full", fullCard, trustVerified, "ok", at)
	if len(findings) != 4 {
		t.Fatalf("agentFindings len = %d, want 4 (trust, security, capability, oauth_hygiene)", len(findings))
	}

	df := discoveryFailedFinding("agent-down", errors.New("connection refused"), at)
	if df.Kind != findingDiscovery || df.Severity != model.SeverityMedium || df.DetailHash == "" {
		t.Fatalf("unexpected discoveryFailedFinding: %+v", df)
	}

	if _, ok := taskStateFinding(interactionSpec{To: "a", State: "  "}, at); ok {
		t.Fatalf("expected blank task state to return ok=false")
	}
	for _, normal := range []TaskState{TaskStateSubmitted, TaskStateWorking, TaskStateCompleted, TaskStateCanceled} {
		if _, ok := taskStateFinding(interactionSpec{To: "a", State: string(normal)}, at); ok {
			t.Fatalf("expected normal state %q to return ok=false", normal)
		}
	}
	for _, notable := range []TaskState{TaskStateFailed, TaskStateRejected, TaskStateAuthRequired, TaskStateInputReq} {
		f, ok := taskStateFinding(interactionSpec{From: "c", To: "a", State: string(notable), Skill: "k"}, at)
		if !ok || f.Kind != findingTask || f.Severity != model.SeverityLow || !strings.Contains(f.Title, string(notable)) {
			t.Fatalf("notable state %q: ok=%v finding=%+v", notable, ok, f)
		}
	}
	fUnknown, ok := taskStateFinding(interactionSpec{To: "a", State: "TASK_STATE_CUSTOM_FUTURE"}, at)
	if !ok || fUnknown.Kind != findingTask || fUnknown.Severity != model.SeverityInfo || !strings.Contains(fUnknown.Title, "unrecognized state") {
		t.Fatalf("unrecognized state: ok=%v finding=%+v", ok, fUnknown)
	}
}
