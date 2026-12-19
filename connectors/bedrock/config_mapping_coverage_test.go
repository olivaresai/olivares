// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package bedrock

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/redact"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestCoverage_BedrockLoadConfigDefaultsEnvAndOverrides(t *testing.T) {
	t.Setenv(envAccessKeyID, "AKIA"+"ENVEXAMPLE")
	t.Setenv(envSecretAccessKey, "env-"+"secret-example-value")
	t.Setenv(envSessionToken, "env-session-tok")

	c, err := loadConfig(sdk.Config{Settings: map[string]string{
		cfgEnableCost:    "true",
		cfgRegion:        "eu-west-1",
		cfgUsageLookback: "-1m",
		cfgCostLookback:  "0s",
		cfgMaxEvents:     "0",
		cfgMaxGuardrails: "-2",
		cfgTimeout:       "0s",
	}})
	if err != nil {
		t.Fatalf("loadConfig with env creds: %v", err)
	}
	if c.creds.akid != "AKIA"+"ENVEXAMPLE" || c.creds.secret != "env-"+"secret-example-value" || c.creds.token != "env-session-tok" {
		t.Errorf("env creds not loaded properly: akid=%q", c.creds.akid)
	}
	if c.bedrockEndpoint != "https://bedrock.eu-west-1.amazonaws.com" {
		t.Errorf("bedrockEndpoint = %q", c.bedrockEndpoint)
	}
	if c.costEndpoint != "https://ce.us-east-1.amazonaws.com" {
		t.Errorf("costEndpoint = %q, want global us-east-1", c.costEndpoint)
	}
	if c.cwLogsEndpoint != "https://logs.eu-west-1.amazonaws.com" {
		t.Errorf("cwLogsEndpoint = %q", c.cwLogsEndpoint)
	}
	if c.usageLookback != defaultUsageLookback || c.costLookback != defaultCostLookback {
		t.Errorf("lookbacks not clamped: usage=%v cost=%v", c.usageLookback, c.costLookback)
	}
	if c.maxEvents != defaultMaxEvents || c.maxGuardrails != defaultMaxGuardrails || c.timeout != defaultTimeout {
		t.Errorf("limits not clamped: events=%d guardrails=%d timeout=%v", c.maxEvents, c.maxGuardrails, c.timeout)
	}
	if c.costService != defaultCostService {
		t.Errorf("costService = %q, want %q", c.costService, defaultCostService)
	}

	// Custom endpoints and explicit creds override env.
	custom, err := loadConfig(sdk.Config{Settings: map[string]string{
		cfgAccessKeyID:      "AKIAEXPLICIT",
		cfgSecretAccessKey:  "explicit-secret",
		cfgAccountID:        "123456789012",
		cfgRegion:           "ap-southeast-1",
		cfgEnableGuardrails: "true",
		cfgCostService:      "Bedrock Custom",
		cfgBedrockEndpoint:  "https://bedrock.local",
		cfgCostEndpoint:     "https://ce.local",
		cfgCWLogsEndpoint:   "https://logs.local",
	}})
	if err != nil {
		t.Fatalf("custom loadConfig: %v", err)
	}
	if custom.creds.akid != "AKIAEXPLICIT" || custom.costService != "Bedrock Custom" {
		t.Errorf("unexpected custom values: %+v", custom)
	}
	if custom.bedrockEndpoint != "https://bedrock.local" || custom.costEndpoint != "https://ce.local" || custom.cwLogsEndpoint != "https://logs.local" {
		t.Errorf("custom endpoints not preserved: %+v", custom)
	}
	if custom.accountScope() != "123456789012/ap-southeast-1" {
		t.Errorf("accountScope = %q", custom.accountScope())
	}
}

func TestCoverage_BedrockConfigHelpers(t *testing.T) {
	if got := (config{region: "us-west-2"}).accountScope(); got != "aws/us-west-2" {
		t.Errorf("default accountScope = %q, want aws/us-west-2", got)
	}
	if (config{usageLogPath: "/tmp/logs"}).needsCreds() {
		t.Error("path-only config must not require creds")
	}
	if !(config{usageLogGroup: "/aws/bedrock/logs"}).needsCreds() {
		t.Error("usageLogGroup must require creds")
	}
	if got := firstNonEmpty("", "", "third", "fourth"); got != "third" {
		t.Errorf("firstNonEmpty = %q, want third", got)
	}
	if got := firstNonEmpty("", ""); got != "" {
		t.Errorf("firstNonEmpty all empty = %q, want empty", got)
	}
}

func TestCoverage_BedrockMappingAndEmit(t *testing.T) {
	at := time.Date(2026, 6, 20, 8, 30, 0, 0, time.UTC)

	pf := postureFinding(model.SeverityHigh, subjectBedrockGuardrail, "gr-1?token=secret123", "Guardrail missing PII filter", "detail-v1", at)
	if pf.Kind != safetyPostureKind || pf.Severity != model.SeverityHigh || pf.SubjectKind != subjectBedrockGuardrail {
		t.Errorf("unexpected postureFinding: %+v", pf)
	}
	if strings.Contains(pf.SubjectRef, "secret123") {
		t.Errorf("SubjectRef must be cleaned: %q", pf.SubjectRef)
	}
	if pf.DetailHash != redact.Hash("detail-v1") {
		t.Errorf("DetailHash = %q, want %q", pf.DetailHash, redact.Hash("detail-v1"))
	}

	rawErr := errors.New("signed request failed with token=secret123")
	hf := healthFinding(subjectCost, "123/us-east-1", "Cost Explorer failed", rawErr, at)
	if hf.Kind != "health" || hf.Severity != model.SeverityMedium || hf.SubjectKind != subjectCost {
		t.Errorf("unexpected healthFinding: %+v", hf)
	}
	if hf.DetailHash != redact.Hash(rawErr.Error()) {
		t.Errorf("DetailHash mismatch: %q", hf.DetailHash)
	}

	sink := &fakeSink{}
	if err := emit(context.Background(), sink, pf); err != nil {
		t.Fatalf("emit: %v", err)
	}
	if len(sink.findings()) != 1 {
		t.Fatalf("expected 1 finding in sink, got %d", len(sink.findings()))
	}

	wantErr := errors.New("sink broken")
	errSink := &fakeSink{emitErr: wantErr}
	if err := emit(context.Background(), errSink, hf); !errors.Is(err, wantErr) {
		t.Errorf("emit err = %v, want %v", err, wantErr)
	}
}

func TestCoverage_BedrockSigV4Sign(t *testing.T) {
	req, err := http.NewRequest(http.MethodGet, "https://bedrock.us-east-1.amazonaws.com/guardrails", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	at := time.Date(2026, 6, 20, 10, 0, 0, 0, time.UTC)
	sign(req, nil, bedrockSigningService, "us-east-1", awsCreds{
		akid:   "AKIDEXAMPLE",
		secret: "wJalrXUt" + "nFEMI/K7MDENG+" + "bPxRfiCYEXAMPLEKEY",
		token:  "sts-session-tok",
	}, at)
	if got := req.Header.Get("Authorization"); !strings.HasPrefix(got, "AWS4-HMAC-SHA256 ") {
		t.Errorf("Authorization = %q, want AWS4-HMAC-SHA256 prefix", got)
	}
	if got := req.Header.Get("X-Amz-Security-Token"); got != "sts-session-tok" {
		t.Errorf("X-Amz-Security-Token = %q, want sts-session-tok", got)
	}
	if req.Header.Get("X-Amz-Date") == "" {
		t.Error("X-Amz-Date must be set by sign")
	}
}
