// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package agentcore

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

func TestPolicyDefinitionKindAndStatementCoverage(t *testing.T) {
	tests := []struct {
		name          string
		def           policyDefinition
		wantKind      string
		wantStatement string
		wantCedarOnly string
	}{
		{
			name:          "cedar statement",
			def:           policyDefinition{Cedar: json.RawMessage(`{"statement":"permit(principal, action, resource);"}`)},
			wantKind:      "cedar",
			wantStatement: "permit(principal, action, resource);",
			wantCedarOnly: "permit(principal, action, resource);",
		},
		{
			name:          "june ga policy statement arm",
			def:           policyDefinition{Policy: json.RawMessage(`{"statement":"forbid(principal, action, resource);"}`)},
			wantKind:      "policy",
			wantStatement: "forbid(principal, action, resource);",
			wantCedarOnly: "",
		},
		{
			name:          "generated arm has no statement",
			def:           policyDefinition{Generated: json.RawMessage(`{"id":"gen-1"}`)},
			wantKind:      "generated",
			wantStatement: "",
			wantCedarOnly: "",
		},
		{
			name:          "null arms yield empty kind",
			def:           policyDefinition{Cedar: json.RawMessage(`null`), Generated: json.RawMessage(`null`), Policy: json.RawMessage(`null`)},
			wantKind:      "",
			wantStatement: "",
			wantCedarOnly: "",
		},
		{
			name:          "malformed cedar json yields empty statement",
			def:           policyDefinition{Cedar: json.RawMessage(`{invalid`)},
			wantKind:      "cedar",
			wantStatement: "",
			wantCedarOnly: "",
		},
	}

	src := &Source{}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.def.kind(); got != tc.wantKind {
				t.Errorf("kind() = %q, want %q", got, tc.wantKind)
			}
			item := policyItem{Definition: tc.def}
			if got := policyStatementText(item); got != tc.wantStatement {
				t.Errorf("policyStatementText() = %q, want %q", got, tc.wantStatement)
			}
			if got := src.getCedarPolicyContent(item); got != tc.wantCedarOnly {
				t.Errorf("getCedarPolicyContent() = %q, want %q", got, tc.wantCedarOnly)
			}
		})
	}
}

func TestGatewayHasPolicyCoverage(t *testing.T) {
	attached := map[string][]gatewayEnforcement{
		"arn:aws:bedrock-agentcore:us-east-1:123:policy-engine/pe-1": {
			{gatewayArn: "arn:aws:bedrock-agentcore:us-east-1:123:gateway/gw-1", gatewayName: "gw-1", enforcementMode: "ENFORCE"},
		},
	}

	tests := []struct {
		name string
		gw   gatewayItem
		eng  map[string][]gatewayEnforcement
		want bool
	}{
		{
			name: "gateway attached",
			gw:   gatewayItem{GatewayArn: "arn:aws:bedrock-agentcore:us-east-1:123:gateway/gw-1"},
			eng:  attached,
			want: true,
		},
		{
			name: "gateway not attached",
			gw:   gatewayItem{GatewayArn: "arn:aws:bedrock-agentcore:us-east-1:123:gateway/gw-2"},
			eng:  attached,
			want: false,
		},
		{
			name: "empty engine map",
			gw:   gatewayItem{GatewayArn: "arn:aws:bedrock-agentcore:us-east-1:123:gateway/gw-1"},
			eng:  nil,
			want: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := gatewayHasPolicy(tc.gw, tc.eng); got != tc.want {
				t.Errorf("gatewayHasPolicy() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRegistryRecordSeverityCoverage(t *testing.T) {
	tests := []struct {
		status string
		want   model.Severity
	}{
		{"CREATE_FAILED", model.SeverityHigh},
		{"UPDATE_FAILED", model.SeverityHigh},
		{"DEPRECATED", model.SeverityMedium},
		{"REJECTED", model.SeverityMedium},
		{"DRAFT", model.SeverityLow},
		{"PENDING_APPROVAL", model.SeverityLow},
		{"CREATING", model.SeverityLow},
		{"UPDATING", model.SeverityLow},
		{"UNKNOWN_STATUS", model.SeverityInfo},
		{"", model.SeverityInfo},
	}

	for _, tc := range tests {
		t.Run(tc.status, func(t *testing.T) {
			if got := registryRecordSeverity(tc.status); got != tc.want {
				t.Errorf("registryRecordSeverity(%q) = %v, want %v", tc.status, got, tc.want)
			}
		})
	}
}

func TestDriftHelpersCoverage(t *testing.T) {
	at := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	f := healthFinding("agentcore.drift", "acct-123", "scan failed", errors.New("boom"), at)
	if f.Kind != "health" || f.Severity != model.SeverityMedium || f.SubjectKind != "agentcore.drift" || f.SubjectRef != "acct-123" || f.Title != "scan failed" || f.DetailHash == "" || !f.OccurredAt.Equal(at) {
		t.Errorf("unexpected healthFinding: %+v", f)
	}

	evalTests := []struct {
		kind string
		want bool
	}{
		{"CUSTOM", true},
		{" custom_llm ", true},
		{"BUILTIN", false},
		{"", false},
	}
	for _, tc := range evalTests {
		if got := evaluatorTypeIsCustom(tc.kind); got != tc.want {
			t.Errorf("evaluatorTypeIsCustom(%q) = %v, want %v", tc.kind, got, tc.want)
		}
	}

	hashTests := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"short", "short"},
		{"123456789012", "123456789012"},
		{"1234567890123456", "123456789012"},
	}
	for _, tc := range hashTests {
		if got := hashPrefix(tc.in); got != tc.want {
			t.Errorf("hashPrefix(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	regionTests := []struct {
		region string
		want   bool
	}{
		{"us-east-1", true},
		{" eu-west-2 ", true},
		{"eu-north-1", true},
		{"ap-southeast-2", true},
		{"ap-northeast-1", true},
		{"us-gov-west-1", true},
		{"us-west-2", false},
		{"", false},
	}
	for _, tc := range regionTests {
		if got := guardrailsSupportedRegion(tc.region); got != tc.want {
			t.Errorf("guardrailsSupportedRegion(%q) = %v, want %v", tc.region, got, tc.want)
		}
	}
}
