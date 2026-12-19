// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestAWSConfigHelpersAndDefaultsCoverage(t *testing.T) {
	if got := (config{}).originAccountRef(); got != "aws" {
		t.Fatalf("empty accountID originAccountRef = %q, want aws", got)
	}
	if got := (config{accountID: "123456789012"}).originAccountRef(); got != "123456789012" {
		t.Fatalf("configured originAccountRef = %q", got)
	}
	if got := (config{accountID: "123456789012", region: "eu-west-1"}).bedrockAccountScope(); got != "123456789012/eu-west-1" {
		t.Fatalf("bedrockAccountScope = %q", got)
	}
	if got := (config{region: "us-west-2"}).bedrockAccountScope(); got != "aws/us-west-2" {
		t.Fatalf("default bedrockAccountScope = %q", got)
	}

	for _, tc := range []struct {
		in, want string
	}{
		{"all", "All"},
		{"  ALL ", "All"},
		{"Local", "Local"},
		{"", "Local"},
		{"invalid", "Local"},
	} {
		if got := normalizePolicyScope(tc.in); got != tc.want {
			t.Errorf("normalizePolicyScope(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	if got := firstNonEmpty("", "", "x", "y"); got != "x" {
		t.Fatalf("firstNonEmpty = %q, want x", got)
	}
	if got := firstNonEmpty("", ""); got != "" {
		t.Fatalf("firstNonEmpty empty = %q", got)
	}
}

func TestAWSLoadConfigEnvFallbackAndBoundsCoverage(t *testing.T) {
	t.Setenv(envAccessKeyID, "AKIA_ENV_FALLBACK_KEY")
	t.Setenv(envSecretAccessKey, "env-secret-value")
	t.Setenv(envSessionToken, "env-session-token")

	c, err := loadConfig(sdk.Config{Settings: map[string]string{
		cfgRegion:        "eu-central-1",
		cfgPolicyScope:   "all",
		cfgLookback:      "-5m",
		cfgMaxEvents:     "0",
		cfgMaxGuardrails: "-10",
		cfgTimeout:       "0s",
	}})
	if err != nil {
		t.Fatalf("loadConfig = %v", err)
	}
	if c.creds.akid != "AKIA_ENV_FALLBACK_KEY" || c.creds.secret != "env-secret-value" || c.creds.token != "env-session-token" {
		t.Fatalf("env fallback creds not loaded: %+v", c.creds)
	}
	if c.cloudTrailEndpoint != "https://cloudtrail.eu-central-1.amazonaws.com" {
		t.Errorf("cloudTrailEndpoint = %q", c.cloudTrailEndpoint)
	}
	if c.bedrockEndpoint != "https://bedrock.eu-central-1.amazonaws.com" {
		t.Errorf("bedrockEndpoint = %q", c.bedrockEndpoint)
	}
	if c.policyScope != "All" {
		t.Errorf("policyScope = %q, want All", c.policyScope)
	}
	if c.lookback != defaultLookback || c.maxEvents != defaultMaxEvents || c.maxGuardrails != defaultMaxGuardrails || c.timeout != defaultTimeout {
		t.Errorf("non-positive bounds did not fall back to defaults: lookback=%v maxEvents=%d maxGuardrails=%d timeout=%v",
			c.lookback, c.maxEvents, c.maxGuardrails, c.timeout)
	}
}

func TestAWSMappingHelpersAndCloseCoverage(t *testing.T) {
	at := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)

	inv := inventoryEdge(originAccount, "123456789012", resIAMRole, "arn:aws:iam::123456789012:role/bot", at)
	if inv.OriginKind != originAccount || inv.ResourceKind != resIAMRole || inv.Mode != model.ModeUnknown ||
		inv.Source != signalAWS || inv.Confidence != model.ConfidenceAttributed || !inv.ObservedAt.Equal(at) {
		t.Fatalf("unexpected inventoryEdge: %+v", inv)
	}

	act := activityEdge("arn:aws:sts::123456789012:assumed-role/bot/s1", "iam.amazonaws.com:ListRoles", "iam.amazonaws.com",
		model.ModeRead, model.ConfidenceAttributed, at)
	if act.OriginKind != originIdentity || act.ResourceKind != resAWSAPI || act.Mode != model.ModeRead ||
		act.Source != model.SignalCloudTrail || act.Confidence != model.ConfidenceAttributed || act.ToolRef != "iam.amazonaws.com" {
		t.Fatalf("unexpected activityEdge: %+v", act)
	}

	hf := healthFinding(subjectBedrock, "123456789012/us-east-1", "AWS Bedrock failed", errors.New("boom"), at)
	if hf.Kind != "health" || hf.Severity != model.SeverityMedium || hf.SubjectKind != subjectBedrock ||
		hf.SubjectRef != "123456789012/us-east-1" || hf.DetailHash == "" || !hf.OccurredAt.Equal(at) {
		t.Fatalf("unexpected healthFinding: %+v", hf)
	}

	s := New()
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close = %v", err)
	}
}
