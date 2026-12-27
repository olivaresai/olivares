// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package a2a

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
)

func TestCapabilityErrorFormattingCoverage(t *testing.T) {
	tests := []struct {
		name string
		err  CapabilityError
		want string
	}{
		{
			name: "agent and skill",
			err:  CapabilityError{Agent: "planner", Skill: "deploy", Reason: "not declared"},
			want: "a2a: capability denied for agent planner skill deploy: not declared",
		},
		{
			name: "agent only",
			err:  CapabilityError{Agent: " planner ", Reason: "no streaming"},
			want: "a2a: capability denied for agent planner: no streaming",
		},
		{
			name: "neither agent nor skill",
			err:  CapabilityError{Reason: "missing scheme"},
			want: "a2a: capability denied: missing scheme",
		},
		{
			name: "whitespace only agent and skill",
			err:  CapabilityError{Agent: "  ", Skill: "\t", Reason: "denied"},
			want: "a2a: capability denied: denied",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.err.Error(); got != tc.want {
				t.Errorf("Error() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRequireDeclaredSkillCoverage(t *testing.T) {
	card := AgentCard{
		Skills: []AgentSkill{
			{ID: "skill-1", Name: "Summarize"},
			{ID: "  skill-2  ", Name: "Translate"},
		},
	}

	tests := []struct {
		name    string
		card    AgentCard
		skill   string
		wantErr bool
	}{
		{name: "blank skill allowed", card: AgentCard{}, skill: "", wantErr: false},
		{name: "whitespace skill allowed", card: AgentCard{}, skill: "  \t ", wantErr: false},
		{name: "match by id", card: card, skill: "skill-1", wantErr: false},
		{name: "match by trimmed id", card: card, skill: "skill-2", wantErr: false},
		{name: "match by name", card: card, skill: "Summarize", wantErr: false},
		{name: "case mismatch denied", card: card, skill: "summarize", wantErr: true},
		{name: "undeclared skill denied", card: card, skill: "deploy", wantErr: true},
		{name: "empty card skills denied", card: AgentCard{}, skill: "skill-1", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := requireDeclaredSkill(tc.card, "agent-a", tc.skill)
			if tc.wantErr {
				var capErr *CapabilityError
				if !errors.As(err, &capErr) {
					t.Fatalf("expected *CapabilityError, got %v", err)
				}
				if capErr.Agent != "agent-a" || capErr.Skill != tc.skill {
					t.Errorf("CapabilityError = %+v, want agent=agent-a skill=%q", capErr, tc.skill)
				}
			} else if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestRequireCardCapabilityFlagsCoverage(t *testing.T) {
	tests := []struct {
		name       string
		caps       *AgentCapabilities
		wantStream bool
		wantPush   bool
		wantExt    bool
	}{
		{name: "nil capabilities", caps: nil, wantStream: false, wantPush: false, wantExt: false},
		{name: "all false", caps: &AgentCapabilities{}, wantStream: false, wantPush: false, wantExt: false},
		{name: "streaming only", caps: &AgentCapabilities{Streaming: true}, wantStream: true, wantPush: false, wantExt: false},
		{name: "push only", caps: &AgentCapabilities{PushNotifications: true}, wantStream: false, wantPush: true, wantExt: false},
		{name: "extended card only", caps: &AgentCapabilities{ExtendedAgentCard: true}, wantStream: false, wantPush: false, wantExt: true},
		{name: "all enabled", caps: &AgentCapabilities{Streaming: true, PushNotifications: true, ExtendedAgentCard: true}, wantStream: true, wantPush: true, wantExt: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			card := AgentCard{Capabilities: tc.caps}
			if got := requireStreaming(card, "a") == nil; got != tc.wantStream {
				t.Errorf("requireStreaming ok = %v, want %v", got, tc.wantStream)
			}
			if got := requirePushNotifications(card, "a") == nil; got != tc.wantPush {
				t.Errorf("requirePushNotifications ok = %v, want %v", got, tc.wantPush)
			}
			if got := requireExtendedCard(card, "a") == nil; got != tc.wantExt {
				t.Errorf("requireExtendedCard ok = %v, want %v", got, tc.wantExt)
			}
		})
	}
}

func TestRequireSecuritySchemeAndCredentialKindCoverage(t *testing.T) {
	tests := []struct {
		name       string
		schemes    map[string]securityScheme
		credKind   string
		wantErr    bool
		wantSubstr string
	}{
		{
			name:       "no schemes denied",
			schemes:    nil,
			credKind:   "",
			wantErr:    true,
			wantSubstr: "no security scheme",
		},
		{
			name:       "unrecognized empty scheme denied",
			schemes:    map[string]securityScheme{"empty": {}},
			credKind:   "",
			wantErr:    true,
			wantSubstr: "no recognized security scheme kind",
		},
		{
			name:     "floor only passes with blank credential",
			schemes:  map[string]securityScheme{"k": {APIKey: &apiKeyScheme{}}},
			credKind: "   ",
			wantErr:  false,
		},
		{
			name:     "exact oauth2 match",
			schemes:  map[string]securityScheme{"oa": {OAuth2: &oauth2Scheme{}}},
			credKind: "oauth2",
			wantErr:  false,
		},
		{
			name:     "oauth2 bearer matches openIdConnect",
			schemes:  map[string]securityScheme{"oidc": {OpenIDConnect: &openIDConnectScheme{}}},
			credKind: "oauth2",
			wantErr:  false,
		},
		{
			name:       "openIdConnect credential does not match oauth2",
			schemes:    map[string]securityScheme{"oa": {OAuth2: &oauth2Scheme{}}},
			credKind:   "openIdConnect",
			wantErr:    true,
			wantSubstr: "incompatible",
		},
		{
			name:       "http basic incompatible with oauth2",
			schemes:    map[string]securityScheme{"oa": {OAuth2: &oauth2Scheme{}}},
			credKind:   "http",
			wantErr:    true,
			wantSubstr: "credential kind http incompatible",
		},
		{
			name:     "exact mutualTLS match",
			schemes:  map[string]securityScheme{"m": {MutualTLS: &mtlsScheme{}}},
			credKind: "mutualTLS",
			wantErr:  false,
		},
		{
			name:     "legacy v0 type fallback matches",
			schemes:  map[string]securityScheme{"legacy": {Type: "http"}},
			credKind: "http",
			wantErr:  false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			card := AgentCard{SecuritySchemes: tc.schemes}
			err := requireSecurityScheme(card, "agent-sec", tc.credKind)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tc.wantSubstr)
				}
				if !strings.Contains(err.Error(), tc.wantSubstr) {
					t.Errorf("error %q does not contain %q", err.Error(), tc.wantSubstr)
				}
			} else if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}

	headerTests := []struct {
		name    string
		headers map[string]string
		want    string
	}{
		{name: "bearer header", headers: map[string]string{"Authorization": "Bearer tok"}, want: "oauth2"},
		{name: "basic header", headers: map[string]string{"authorization": "Basic abc"}, want: "http"},
		{name: "digest header", headers: map[string]string{"Authorization": "Digest xyz"}, want: "http"},
		{name: "x-api-key header", headers: map[string]string{"X-API-Key": "k"}, want: "apiKey"},
		{name: "api-key header", headers: map[string]string{"api-key": "k"}, want: "apiKey"},
		{name: "apikey header", headers: map[string]string{"ApiKey": "k"}, want: "apiKey"},
		{name: "non-auth headers only", headers: map[string]string{"Accept": "application/json"}, want: ""},
		{name: "nil headers", headers: nil, want: ""},
	}

	for _, tc := range headerTests {
		t.Run(tc.name, func(t *testing.T) {
			if got := credentialSchemeKind(tc.headers); got != tc.want {
				t.Errorf("credentialSchemeKind(%v) = %q, want %q", tc.headers, got, tc.want)
			}
		})
	}
}

// A card that says «HTTP authentication, scheme Bearer» asks for exactly the bearer token
// a delegation carries. The cards are read from their JSON, as a peer serves them.
func TestABearerTokenFitsAnHTTPBearerCard(t *testing.T) {
	for _, tc := range []struct {
		name, scheme string
		refused      string // what the refusal names; empty when the token fits
	}{
		{name: "v1.0 card", scheme: `{"httpAuthSecurityScheme":{"scheme":"Bearer"}}`},
		{name: "v1.0 card, another letter case and a token format", scheme: `{"httpAuthSecurityScheme":{"scheme":"bearer","bearerFormat":"JWT"}}`},
		{name: "v0.x card", scheme: `{"type":"http","scheme":"bearer"}`},
		{name: "v1.0 card that asks for Basic", scheme: `{"httpAuthSecurityScheme":{"scheme":"Basic"}}`, refused: `[http "Basic"]`},
		{name: "v0.x card that asks for Digest", scheme: `{"type":"http","scheme":"digest"}`, refused: `[http "digest"]`},
		{name: "v1.0 card that names no HTTP scheme", scheme: `{"httpAuthSecurityScheme":{}}`, refused: `[http]`},
		{name: "an API key named bearer", scheme: `{"type":"apiKey","scheme":"bearer"}`, refused: `[apiKey]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			card, err := decodeCardTyped([]byte(`{"name":"billing","securitySchemes":{"main":` + tc.scheme + `}}`))
			if err != nil {
				t.Fatal(err)
			}
			err = requireSecurityScheme(card, "billing", credentialSchemeKind(map[string]string{"Authorization": "Bearer tok"}))
			if tc.refused == "" {
				if err != nil {
					t.Fatalf("a bearer token was refused: %v", err)
				}
				return
			}
			var refusal *CapabilityError
			if !errors.As(err, &refusal) || !strings.Contains(refusal.Reason, "incompatible") || !strings.Contains(refusal.Reason, tc.refused) {
				t.Fatalf("error = %v, want a CapabilityError that names %s", err, tc.refused)
			}
		})
	}
}

func TestMethodsAndCardHelpersCoverage(t *testing.T) {
	codeTests := []struct {
		code int
		want string
	}{
		{-32001, "TaskNotFoundError"},
		{-32002, "TaskNotCancelableError"},
		{-32003, "PushNotificationNotSupportedError"},
		{-32004, "UnsupportedOperationError"},
		{-32005, "ContentTypeNotSupportedError"},
		{-32006, "InvalidAgentResponseError"},
		{-32007, "ExtendedAgentCardNotConfiguredError"},
		{-32008, "ExtensionSupportRequiredError"},
		{-32009, "VersionNotSupportedError"},
		{-32600, ""},
	}
	for _, tc := range codeTests {
		if got := a2aErrorName(tc.code); got != tc.want {
			t.Errorf("a2aErrorName(%d) = %q, want %q", tc.code, got, tc.want)
		}
	}

	ifaceTests := []struct {
		name    string
		ifaces  []AgentInterface
		wantOK  bool
		wantURL string
	}{
		{
			name:    "picks first valid v1 JSONRPC",
			ifaces:  []AgentInterface{{URL: "https://grpc.example", ProtocolBinding: "GRPC", ProtocolVersion: "1.0"}, {URL: "https://rpc.example", ProtocolBinding: "JSONRPC", ProtocolVersion: "1.0"}},
			wantOK:  true,
			wantURL: "https://rpc.example",
		},
		{
			name:    "lenient empty version accepted",
			ifaces:  []AgentInterface{{URL: "https://rpc.example", ProtocolBinding: "JSONRPC", ProtocolVersion: ""}},
			wantOK:  true,
			wantURL: "https://rpc.example",
		},
		{
			name:   "major v2 rejected",
			ifaces: []AgentInterface{{URL: "https://rpc.example", ProtocolBinding: "JSONRPC", ProtocolVersion: "2.0"}},
			wantOK: false,
		},
		{
			name:   "blank URL rejected",
			ifaces: []AgentInterface{{URL: "   ", ProtocolBinding: "JSONRPC", ProtocolVersion: "1.0"}},
			wantOK: false,
		},
	}
	for _, tc := range ifaceTests {
		t.Run(tc.name, func(t *testing.T) {
			card := AgentCard{SupportedInterfaces: tc.ifaces}
			got, ok := card.jsonrpcInterface()
			if ok != tc.wantOK || got.URL != tc.wantURL {
				t.Errorf("jsonrpcInterface() = (%+v, %v), want (URL=%q, %v)", got, ok, tc.wantURL, tc.wantOK)
			}
		})
	}

	card := AgentCard{
		Skills: []AgentSkill{
			{ID: "b", Name: "B"},
			{ID: "", Name: "a"},
			{ID: "b", Name: "Duplicate"},
		},
		Capabilities: &AgentCapabilities{
			Streaming:         true,
			PushNotifications: true,
			ExtendedAgentCard: true,
			Extensions: []agentExtension{
				{URI: "https://ext.example/v1", Required: true},
				{URI: "https://ext.example/opt", Required: false},
			},
		},
	}
	wantSkills := []string{"a", "b"}
	if got := card.skillRefs(); !slices.Equal(got, wantSkills) {
		t.Errorf("skillRefs() = %v, want %v", got, wantSkills)
	}
	wantLabels := []string{"ext:https://ext.example/opt", "ext:https://ext.example/v1(required)", "extended-card", "push", "streaming"}
	if got := card.capabilityLabels(); !slices.Equal(got, wantLabels) {
		t.Errorf("capabilityLabels() = %v, want %v", got, wantLabels)
	}

	stateTests := []struct {
		state   TaskState
		known   bool
		notable bool
	}{
		{TaskStateCompleted, true, false},
		{TaskStateSubmitted, true, false},
		{TaskStateFailed, true, true},
		{TaskStateRejected, true, true},
		{TaskStateAuthRequired, true, true},
		{TaskStateInputReq, true, true},
		{TaskState("TASK_STATE_CUSTOM"), false, false},
	}
	for _, tc := range stateTests {
		if got := tc.state.known(); got != tc.known {
			t.Errorf("%q.known() = %v, want %v", tc.state, got, tc.known)
		}
		if got := tc.state.notable(); got != tc.notable {
			t.Errorf("%q.notable() = %v, want %v", tc.state, got, tc.notable)
		}
	}
}

func TestLoadConfigCoverage(t *testing.T) {
	tests := []struct {
		name         string
		settings     map[string]string
		wantErr      bool
		wantTimeout  time.Duration
		wantWellKnwn string
		wantAllowJKU bool
	}{
		{
			name:     "empty settings rejected",
			settings: map[string]string{},
			wantErr:  true,
		},
		{
			name:     "invalid agents JSON rejected",
			settings: map[string]string{cfgAgents: "{not-json"},
			wantErr:  true,
		},
		{
			name:     "invalid interactions JSON rejected",
			settings: map[string]string{cfgInteractions: "{not-json"},
			wantErr:  true,
		},
		{
			name:     "unnamed agent rejected",
			settings: map[string]string{cfgAgents: `[{"url":"https://a.example"}]`},
			wantErr:  true,
		},
		{
			name: "valid agents with defaults and negative timeout normalized",
			settings: map[string]string{
				cfgAgents:  `[{"name":"a1","url":"https://a.example"}]`,
				cfgTimeout: "-5s",
			},
			wantErr:      false,
			wantTimeout:  defaultTimeout,
			wantWellKnwn: WellKnownCardPath,
			wantAllowJKU: false,
		},
		{
			name: "valid interactions with custom timeout and well-known path",
			settings: map[string]string{
				cfgInteractions: `[{"from":"p","to":"a","state":"TASK_STATE_COMPLETED"}]`,
				cfgTimeout:      "10s",
				cfgWellKnown:    "/custom/card.json",
				cfgAllowJKU:     "true",
			},
			wantErr:      false,
			wantTimeout:  10 * time.Second,
			wantWellKnwn: "/custom/card.json",
			wantAllowJKU: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := loadConfig(sdk.Config{Settings: tc.settings})
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %+v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.timeout != tc.wantTimeout {
				t.Errorf("timeout = %v, want %v", got.timeout, tc.wantTimeout)
			}
			if got.wellKnownPath != tc.wantWellKnwn {
				t.Errorf("wellKnownPath = %q, want %q", got.wellKnownPath, tc.wantWellKnwn)
			}
			if got.allowJKU != tc.wantAllowJKU {
				t.Errorf("allowJKU = %v, want %v", got.allowJKU, tc.wantAllowJKU)
			}
		})
	}
}
