// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package bedrockid

import (
	"sync"
	"testing"

	"github.com/olivaresai/olivares/sdk/model"
)

func TestBaseModelIDARNAndEdgeCasesP66(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", ""},
		{"bare with slash non-arn", "vendor/model-v1", "vendor/model-v1"},
		{"arn without slash", "arn:aws:bedrock:us-east-1::no-slash", "arn:aws:bedrock:us-east-1::no-slash"},
		{"arn multiple slashes", "arn:aws:bedrock:us-east-1:123456789012:custom/nested/anthropic.claude-sonnet-4-5", "anthropic.claude-sonnet-4-5"},
		{"arn trailing slash", "arn:aws:bedrock:us-east-1::foundation-model/", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := BaseModelID(tc.in); got != tc.want {
				t.Fatalf("BaseModelID(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestGatewayAllGeoPrefixesAndBoundariesP66(t *testing.T) {
	legacy := []string{
		"us.amazon.nova-lite-v1:0",
		"eu.mistral.mistral-large",
		"apac.anthropic.claude-sonnet-4-5",
		"global.cohere.command-r",
		"us-gov.meta.llama3-70b",
		"arn:aws:bedrock:eu-west-1:111122223333:inference-profile/eu.anthropic.claude-opus-4-8",
		"arn:aws:bedrock:ap-southeast-1:111122223333:inference-profile/apac.amazon.nova-pro-v1:0",
		"arn:aws:bedrock:us-gov-west-1:111122223333:inference-profile/us-gov.anthropic.claude-3-5",
		"",
		"opaque-profile-id",
		"arn:aws:bedrock:us-east-1::foundation-model/",
	}
	for _, id := range legacy {
		if got := Gateway(id); got != model.GatewayBedrockLegacy {
			t.Errorf("Gateway(%q) = %q, want %q", id, got, model.GatewayBedrockLegacy)
		}
	}

	mantle := []string{
		"usa.custom-model-v1",
		"euro.custom-model-v1",
		"apache.custom-model-v1",
		"globalcorp.custom-model-v1",
		"us-govcloud.custom-model-v1",
		"US.anthropic.claude-opus-4-8",
		"arn:aws:bedrock:us-east-1::foundation-model/cohere.command-r-plus-v1:0",
	}
	for _, id := range mantle {
		if got := Gateway(id); got != model.GatewayBedrockMantle {
			t.Errorf("Gateway(%q) = %q, want %q", id, got, model.GatewayBedrockMantle)
		}
	}
}

func TestIsClaudeNamespaceAndBoundaryCasesP66(t *testing.T) {
	wantTrue := []string{
		"anthropic.claude-3-5-haiku-20241022-v1:0",
		"eu.anthropic.claude-sonnet-4-5",
		"global.anthropic.claude-opus-4-8",
		"arn:aws:bedrock:us-east-1:123456789012:inference-profile/us.anthropic.claude-sonnet-4-5",
	}
	for _, id := range wantTrue {
		if !IsClaude(id) {
			t.Errorf("IsClaude(%q) = false, want true", id)
		}
	}

	wantFalse := []string{
		"",
		"Anthropic.Claude-3-5",
		"arn:aws:bedrock:us-west-2:123456789012:application-inference-profile/MyClaudeProfile",
		"arn:aws:bedrock:us-east-1:123456789012:anthropic.claude/amazon.titan-text-v1",
		"anthropic.other-model-v1",
	}
	for _, id := range wantFalse {
		if IsClaude(id) {
			t.Errorf("IsClaude(%q) = true, want false", id)
		}
	}
}

func TestHasGeoPrefixDirectP66(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"", false},
		{"us", false},
		{"us.", true},
		{"eu.model", true},
		{"apac.model", true},
		{"global.model", true},
		{"us-gov.model", true},
		{".us.model", false},
		{"cohere.command", false},
	}
	for _, tc := range cases {
		if got := hasGeoPrefix(tc.in); got != tc.want {
			t.Errorf("hasGeoPrefix(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestConcurrentClassificationDeterminismP66(t *testing.T) {
	inputs := []struct {
		id     string
		base   string
		gw     model.Gateway
		claude bool
	}{
		{"anthropic.claude-opus-4-8", "anthropic.claude-opus-4-8", model.GatewayBedrockMantle, true},
		{"us.anthropic.claude-sonnet-4-5", "us.anthropic.claude-sonnet-4-5", model.GatewayBedrockLegacy, true},
		{"arn:aws:bedrock:us-east-1::foundation-model/amazon.titan-text-v1", "amazon.titan-text-v1", model.GatewayBedrockMantle, false},
		{"arn:aws:bedrock:us-west-2:123456789012:application-inference-profile/OpaqueApp", "OpaqueApp", model.GatewayBedrockLegacy, false},
	}

	const workers = 12
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				for _, tc := range inputs {
					if got := BaseModelID(tc.id); got != tc.base {
						t.Errorf("BaseModelID(%q) = %q, want %q", tc.id, got, tc.base)
					}
					if got := Gateway(tc.id); got != tc.gw {
						t.Errorf("Gateway(%q) = %q, want %q", tc.id, got, tc.gw)
					}
					if got := IsClaude(tc.id); got != tc.claude {
						t.Errorf("IsClaude(%q) = %v, want %v", tc.id, got, tc.claude)
					}
				}
			}
		}()
	}
	wg.Wait()
}
