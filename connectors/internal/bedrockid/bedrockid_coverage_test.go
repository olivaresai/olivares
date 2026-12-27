// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package bedrockid

import (
	"testing"

	"github.com/olivaresai/olivares/sdk/model"
)

func TestBaseModelIDEdgeCasesCoverage(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"empty string", "", ""},
		{"arn without slash", "arn:aws:bedrock:us-east-1::foundation-model", "arn:aws:bedrock:us-east-1::foundation-model"},
		{"arn with trailing slash", "arn:aws:bedrock:us-east-1::foundation-model/", ""},
		{"arn with multiple slashes", "arn:aws:bedrock:us-east-1:111122223333:custom/nested/anthropic.claude-sonnet-4-6", "anthropic.claude-sonnet-4-6"},
		{"non-arn with slash unchanged", "custom/anthropic.claude-opus-4-8", "custom/anthropic.claude-opus-4-8"},
		{"uppercase ARN prefix not stripped", "ARN:aws:bedrock:us-east-1::foundation-model/anthropic.claude-opus-4-8", "ARN:aws:bedrock:us-east-1::foundation-model/anthropic.claude-opus-4-8"},
		{"whitespace unchanged", "   ", "   "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := BaseModelID(tc.in); got != tc.want {
				t.Errorf("BaseModelID(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestHasGeoPrefixCoverage(t *testing.T) {
	cases := []struct {
		id   string
		want bool
	}{
		{"us.anthropic.claude-opus-4-8", true},
		{"eu.amazon.nova-pro-v1:0", true},
		{"jp.anthropic.claude-sonnet-5-5", true},
		{"au.anthropic.claude-sonnet-5-5", true},
		{"apac.meta.llama3-70b", true},
		{"global.cohere.command-r", true},
		{"us-gov.anthropic.claude-3-5", true},
		{"usa.vendor-model", false},
		{"europe.vendor-model", false},
		{"apach.vendor-model", false},
		{"globalx.vendor-model", false},
		{"us-gov-east.vendor-model", false},
		{"US.anthropic.claude-opus-4-8", false},
		{"EU.amazon.nova-pro", false},
		{"us", false},
		{"", false},
		{".anthropic.claude", false},
	}
	for _, tc := range cases {
		if got := hasGeoPrefix(tc.id); got != tc.want {
			t.Errorf("hasGeoPrefix(%q) = %v, want %v", tc.id, got, tc.want)
		}
	}
}

func TestGatewayAndIsClaudeEdgeCasesCoverage(t *testing.T) {
	gatewayCases := []struct {
		id   string
		want model.Gateway
	}{
		{"", model.GatewayBedrockLegacy},
		{"arn:aws:bedrock:us-east-1::foundation-model", model.GatewayBedrockLegacy},
		{"arn:aws:bedrock:us-east-1::foundation-model/", model.GatewayBedrockLegacy},
		{"usa.vendor-model", model.GatewayBedrockMantle},
		{"eu-west.vendor-model", model.GatewayBedrockMantle},
		{"arn:aws:bedrock:eu-west-1:111122223333:inference-profile/eu.amazon.nova-lite-v1:0", model.GatewayBedrockLegacy},
		{"arn:aws:bedrock:ap-southeast-1:111122223333:inference-profile/apac.anthropic.claude-sonnet-4-6", model.GatewayBedrockLegacy},
		{"arn:aws:bedrock:us-gov-west-1:111122223333:inference-profile/us-gov.anthropic.claude-3-5", model.GatewayBedrockLegacy},
	}
	for _, tc := range gatewayCases {
		if got := Gateway(tc.id); got != tc.want {
			t.Errorf("Gateway(%q) = %q, want %q", tc.id, got, tc.want)
		}
	}

	claudeCases := []struct {
		id   string
		want bool
	}{
		{"arn:aws:bedrock:eu-west-1:111122223333:inference-profile/eu.anthropic.claude-sonnet-4-6", true},
		{"arn:aws:bedrock:us-east-1:111122223333:application-inference-profile/anthropic.claude", true},
		{"arn:aws:bedrock:us-east-1::foundation-model/", false},
		{"ANTHROPIC.CLAUDE-opus-4-8", false},
		{"anthropic.other-model-v1", false},
		{"claude-opus-4-8", false},
	}
	for _, tc := range claudeCases {
		if got := IsClaude(tc.id); got != tc.want {
			t.Errorf("IsClaude(%q) = %v, want %v", tc.id, got, tc.want)
		}
	}
}
