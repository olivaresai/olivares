// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package cloudqueue

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/brokerobs"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestLoadConfigDefaultsAndOverridesCoverage(t *testing.T) {
	t.Setenv(envAccessKeyID, "AKIAENV")
	t.Setenv(envSecretAccessKey, "envsecret")
	t.Setenv(envSessionToken, "envtoken")

	cases := []struct {
		name     string
		settings map[string]string
		wantErr  string
		check    func(t *testing.T, c config)
	}{
		{
			name:     "missing provider",
			settings: map[string]string{},
			wantErr:  "required",
		},
		{
			name:     "unsupported provider",
			settings: map[string]string{cfgProvider: "azure"},
			wantErr:  "unsupported",
		},
		{
			name: "aws defaults, env creds, negative timeout clamped",
			settings: map[string]string{
				cfgProvider: " AWS ",
				cfgRegion:   "eu-central-1",
				cfgTimeout:  "-10s",
			},
			check: func(t *testing.T, c config) {
				if c.provider != providerAWS {
					t.Fatalf("provider = %q, want aws", c.provider)
				}
				if c.timeout != defaultTimeout {
					t.Fatalf("timeout = %v, want %v", c.timeout, defaultTimeout)
				}
				if c.creds.AKID != "AKIAENV" || c.creds.Secret != "envsecret" || c.creds.Token != "envtoken" {
					t.Fatalf("env creds not loaded: %+v", c.creds)
				}
				if c.sqsEndpoint != "https://sqs.eu-central-1.amazonaws.com" {
					t.Fatalf("sqsEndpoint = %q", c.sqsEndpoint)
				}
				if c.snsEndpoint != "https://sns.eu-central-1.amazonaws.com" {
					t.Fatalf("snsEndpoint = %q", c.snsEndpoint)
				}
				if c.evbEndpoint != "https://events.eu-central-1.amazonaws.com" {
					t.Fatalf("evbEndpoint = %q", c.evbEndpoint)
				}
				if c.egressSource != defaultEgressSource {
					t.Fatalf("egressSource = %q", c.egressSource)
				}
			},
		},
		{
			name: "gcp explicit overrides",
			settings: map[string]string{
				cfgProvider:       "GCP",
				cfgProject:        "proj-123",
				cfgAccessToken:    "tok-abc",
				cfgPubSubEndpoint: "https://pubsub.internal.example",
				cfgEgressTarget:   "alerts",
				cfgEgressSource:   "/custom/source",
				cfgOTel:           "true",
				cfgTimeout:        "15s",
			},
			check: func(t *testing.T, c config) {
				if c.provider != providerGCP || c.project != "proj-123" {
					t.Fatalf("gcp fields wrong: %+v", c)
				}
				if c.pubsubEndpoint != "https://pubsub.internal.example" {
					t.Fatalf("pubsubEndpoint = %q", c.pubsubEndpoint)
				}
				if c.egressSource != "/custom/source" || !c.otel || c.timeout != 15*time.Second {
					t.Fatalf("override fields wrong: %+v", c)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, err := loadConfig(sdk.Config{Settings: tc.settings})
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("loadConfig() err = %v, want substring %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("loadConfig() unexpected error: %v", err)
			}
			if tc.check != nil {
				tc.check(t, c)
			}
		})
	}
}

func TestConfigOriginRefAndValidationCoverage(t *testing.T) {
	originCases := []struct {
		name string
		cfg  config
		want string
	}{
		{"aws with account id", config{provider: providerAWS, accountID: "123456789012"}, "123456789012"},
		{"aws default fallback", config{provider: providerAWS}, "aws"},
		{"gcp with project", config{provider: providerGCP, project: "my-proj"}, "my-proj"},
		{"gcp default fallback", config{provider: providerGCP}, "gcp"},
	}
	for _, tc := range originCases {
		t.Run("originRef/"+tc.name, func(t *testing.T) {
			if got := tc.cfg.originRef(); got != tc.want {
				t.Fatalf("originRef() = %q, want %q", got, tc.want)
			}
		})
	}

	outputCases := []struct {
		name    string
		cfg     config
		wantErr string
	}{
		{
			name:    "missing target",
			cfg:     config{provider: providerAWS},
			wantErr: cfgEgressTarget,
		},
		{
			name:    "aws missing creds",
			cfg:     config{provider: providerAWS, egressTarget: "arn:aws:sns:us-east-1:123:t"},
			wantErr: "missing credentials",
		},
		{
			name:    "gcp missing project",
			cfg:     config{provider: providerGCP, egressTarget: "alerts", accessToken: "tok"},
			wantErr: cfgProject,
		},
		{
			name:    "gcp missing token",
			cfg:     config{provider: providerGCP, egressTarget: "alerts", project: "p"},
			wantErr: cfgAccessToken,
		},
		{
			name: "gcp valid",
			cfg:  config{provider: providerGCP, egressTarget: "alerts", project: "p", accessToken: "tok"},
		},
	}
	for _, tc := range outputCases {
		t.Run("validateOutput/"+tc.name, func(t *testing.T) {
			err := tc.cfg.validateOutput()
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("validateOutput() unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("validateOutput() err = %v, want substring %q", err, tc.wantErr)
			}
		})
	}

	if got := firstNonEmpty("", "", "hit", "later"); got != "hit" {
		t.Fatalf("firstNonEmpty() = %q, want hit", got)
	}
	if got := firstNonEmpty("", ""); got != "" {
		t.Fatalf("firstNonEmpty(empty) = %q, want empty", got)
	}
}

type errSink struct {
	err error
}

func (s errSink) Emit(_ context.Context, _ model.Observation) error {
	return s.err
}

func TestMappingEdgesFindingsAndEmitCoverage(t *testing.T) {
	at := time.Date(2026, 7, 1, 15, 0, 0, 0, time.UTC)

	top := topologyEdge(originAWSAccount, "111122223333", resSQSQueue, "orders-q", brokerobs.SignalSQS, at)
	if top.OriginKind != originAWSAccount || top.OriginRef != "111122223333" || top.ResourceKind != resSQSQueue || top.Mode != model.ModeUnknown {
		t.Fatalf("topologyEdge() wrong: %+v", top)
	}
	if top.Confidence != model.ConfidenceAttributed || !top.ObservedAt.Equal(at) {
		t.Fatalf("topologyEdge() metadata wrong: %+v", top)
	}

	fan := fanoutEdge(resPubSubSub, "sub-1", resPubSubTopic, "topic-1", model.ModeRead, brokerobs.SignalPubSub, at)
	if fan.OriginKind != resPubSubSub || fan.ResourceKind != resPubSubTopic || fan.Mode != model.ModeRead {
		t.Fatalf("fanoutEdge() wrong: %+v", fan)
	}

	hf := healthFinding(subjectPubSub, "proj-1", "Pub/Sub unreachable", errors.New("token=secret-value 403"), at)
	if hf.Kind != "health" || hf.Severity != model.SeverityMedium || hf.SubjectKind != subjectPubSub || hf.SubjectRef != "proj-1" {
		t.Fatalf("healthFinding() wrong: %+v", hf)
	}
	if len(hf.DetailHash) != 64 || strings.Contains(hf.Title, "secret-value") {
		t.Fatalf("healthFinding() minimal-data invariant violated: %+v", hf)
	}

	sink := &fakeSink{}
	if err := emit(context.Background(), sink, top); err != nil {
		t.Fatalf("emit() unexpected error: %v", err)
	}
	if len(sink.obs) != 1 {
		t.Fatalf("expected 1 observation emitted, got %d", len(sink.obs))
	}
	wantErr := errors.New("sink boom")
	if err := emit(context.Background(), errSink{err: wantErr}, hf); !errors.Is(err, wantErr) {
		t.Fatalf("emit() err = %v, want %v", err, wantErr)
	}
}
