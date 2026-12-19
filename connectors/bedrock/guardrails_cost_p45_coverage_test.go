// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package bedrock

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

type roundTripFuncP45 func(*http.Request) (*http.Response, error)

func (f roundTripFuncP45) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

type captureSinkP45 struct {
	obs []model.Observation
}

func (s *captureSinkP45) Emit(_ context.Context, obs model.Observation) error {
	s.obs = append(s.obs, obs)
	return nil
}

func jsonRespP45(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestParseUSDToMicrosPrecisionAndErrorsP45(t *testing.T) {
	t.Parallel()

	cases := []struct {
		in      string
		want    int64
		wantErr bool
	}{
		{"0", 0, false},
		{"12.4831200000", 12_483_120, false},
		{"  -3.50 ", -3_500_000, false},
		{".25", 250_000, false},
		{"1.0000005", 1_000_001, false}, // half-up rounding on 7th digit
		{"1.0000004", 1_000_000, false},
		{"", 0, true},
		{"abc", 0, true},
		{"1.23x4", 0, true},
		{"999999999999999999", 0, true}, // overflow guard
	}
	for _, tc := range cases {
		got, err := parseUSDToMicros(tc.in)
		if (err != nil) != tc.wantErr {
			t.Fatalf("parseUSDToMicros(%q): err=%v, wantErr=%v", tc.in, err, tc.wantErr)
		}
		if !tc.wantErr && got != tc.want {
			t.Fatalf("parseUSDToMicros(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestEmitCostResultsBilledEstimatedAndCreditsP45(t *testing.T) {
	t.Parallel()

	src := &Source{}
	sink := &captureSinkP45{}
	at := time.Date(2026, 8, 10, 15, 0, 0, 0, time.UTC)

	resp := ceResponse{
		ResultsByTime: []ceResultByTime{
			{
				TimePeriod: ceDateInterval{Start: "2026-08-08", End: "2026-08-09"},
				Estimated:  false,
				Groups: []ceGroup{
					{Keys: []string{"USE1-Claude-input"}, Metrics: map[string]ceMetricValue{ceMetricUnblended: {Amount: "4.25", Unit: "USD"}}},
					{Keys: []string{"USE1-Zero"}, Metrics: map[string]ceMetricValue{ceMetricUnblended: {Amount: "0.000000", Unit: "USD"}}},
					{Keys: []string{"USE1-Bad"}, Metrics: map[string]ceMetricValue{ceMetricUnblended: {Amount: "not-a-num", Unit: "USD"}}},
					{Keys: []string{"USE1-MissingMetric"}, Metrics: map[string]ceMetricValue{}},
				},
			},
			{
				TimePeriod: ceDateInterval{Start: "bad-date", End: "2026-08-10"},
				Estimated:  true,
				Groups: []ceGroup{
					{Keys: []string{"USE1-Credit"}, Metrics: map[string]ceMetricValue{ceMetricUnblended: {Amount: "-1.10", Unit: "USD"}}},
				},
			},
		},
	}

	if err := src.emitCostResults(context.Background(), sink, resp, at); err != nil {
		t.Fatalf("emitCostResults: %v", err)
	}
	if len(sink.obs) != 2 {
		t.Fatalf("got %d observations, want 2", len(sink.obs))
	}

	c0 := sink.obs[0].(model.CostSample)
	if c0.ProviderRef != ProviderBedrock || c0.ModelRef != "USE1-Claude-input" || c0.CostMicroUSD != 4_250_000 || c0.Provenance != model.ProvenanceBilled {
		t.Fatalf("unexpected first sample: %+v", c0)
	}
	if !c0.OccurredAt.Equal(time.Date(2026, 8, 8, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("first sample time = %v", c0.OccurredAt)
	}

	c1 := sink.obs[1].(model.CostSample)
	if c1.ModelRef != "USE1-Credit" || c1.CostMicroUSD != -1_100_000 || c1.Provenance != model.ProvenanceEstimated || !c1.OccurredAt.Equal(at) {
		t.Fatalf("unexpected second sample: %+v", c1)
	}
}

func TestGuardrailPolicyHelpersP45(t *testing.T) {
	t.Parallel()

	empty := getGuardrailResponse{}
	c, tp, w, pii, g := guardrailPolicyCounts(empty)
	if c != 0 || tp != 0 || w != 0 || pii != 0 || g != 0 {
		t.Fatalf("empty counts = %d %d %d %d %d", c, tp, w, pii, g)
	}
	if guardrailHasPromptAttack(empty) || guardrailHasAutomatedReasoning(empty) {
		t.Fatalf("empty guardrail should report false for prompt attack and automated reasoning")
	}

	full := getGuardrailResponse{
		Status: "READY",
		ContentPolicy: &struct {
			Filters []struct {
				Type string `json:"type"`
			} `json:"filters"`
		}{
			Filters: []struct {
				Type string `json:"type"`
			}{{Type: "HATE"}, {Type: "prompt_attack"}},
		},
		TopicPolicy: &struct {
			Topics []struct {
				Name string `json:"name"`
			} `json:"topics"`
		}{
			Topics: []struct {
				Name string `json:"name"`
			}{{Name: "t1"}},
		},
		WordPolicy: &struct {
			Words            []struct{} `json:"words"`
			ManagedWordLists []struct{} `json:"managedWordLists"`
		}{
			Words:            make([]struct{}, 2),
			ManagedWordLists: make([]struct{}, 1),
		},
		SensitiveInformationPolicy: &struct {
			PiiEntities []struct{} `json:"piiEntities"`
			Regexes     []struct{} `json:"regexes"`
		}{
			PiiEntities: make([]struct{}, 3),
			Regexes:     make([]struct{}, 1),
		},
		ContextualGroundingPolicy: &struct {
			Filters []struct{} `json:"filters"`
		}{
			Filters: make([]struct{}, 2),
		},
		AutomatedReasoningPolicy: &struct {
			Policies []string `json:"policies"`
		}{
			Policies: []string{"arn:aws:bedrock:us-east-1:123456789012:automated-reasoning-policy/p1"},
		},
	}

	c, tp, w, pii, g = guardrailPolicyCounts(full)
	if c != 2 || tp != 1 || w != 3 || pii != 4 || g != 2 {
		t.Fatalf("full counts = (%d,%d,%d,%d,%d), want (2,1,3,4,2)", c, tp, w, pii, g)
	}
	if !guardrailHasPromptAttack(full) || !guardrailHasAutomatedReasoning(full) {
		t.Fatalf("expected prompt_attack and automated_reasoning to be true")
	}
}

func TestGatherGuardrailsEmptyGapsAndLoggingP45(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 8, 10, 12, 0, 0, 0, time.UTC)

	// 1. Zero guardrails + logging disabled => two Medium posture findings.
	srcEmpty := &Source{
		cfg: config{
			region:          "us-east-1",
			accountID:       "111122223333",
			bedrockEndpoint: "https://bedrock.example.test",
			maxGuardrails:   10,
			creds:           awsCreds{akid: "AKIA", secret: "SECRET"},
		},
		client: &http.Client{
			Transport: roundTripFuncP45(func(req *http.Request) (*http.Response, error) {
				switch req.URL.Path {
				case "/guardrails":
					return jsonRespP45(http.StatusOK, `{"guardrails":[]}`), nil
				case loggingConfigPath:
					return jsonRespP45(http.StatusOK, `{}`), nil
				default:
					return jsonRespP45(http.StatusNotFound, `{}`), nil
				}
			}),
		},
	}
	sink := &captureSinkP45{}
	if err := srcEmpty.gatherGuardrails(context.Background(), sink, at); err != nil {
		t.Fatalf("gatherGuardrails empty: %v", err)
	}
	if len(sink.obs) != 2 {
		t.Fatalf("expected 2 findings, got %d", len(sink.obs))
	}
	f0 := sink.obs[0].(model.FindingReport)
	f1 := sink.obs[1].(model.FindingReport)
	if f0.SubjectKind != subjectBedrockGuardrail || f0.Severity != model.SeverityMedium {
		t.Fatalf("unexpected empty guardrail finding: %+v", f0)
	}
	if f1.SubjectKind != subjectBedrockLogging || f1.Severity != model.SeverityMedium {
		t.Fatalf("unexpected logging disabled finding: %+v", f1)
	}

	// 2. Two guardrails with maxGuardrails=1 => partial finding + 1 guardrail gap finding + logging enabled Info finding.
	srcPartial := &Source{
		cfg: config{
			region:          "us-west-2",
			bedrockEndpoint: "https://bedrock.example.test",
			maxGuardrails:   1,
			creds:           awsCreds{akid: "AKIA", secret: "SECRET"},
		},
		client: &http.Client{
			Transport: roundTripFuncP45(func(req *http.Request) (*http.Response, error) {
				switch req.URL.Path {
				case "/guardrails":
					return jsonRespP45(http.StatusOK, `{"guardrails":[{"id":"gr-1","name":"Primary","version":""},{"id":"gr-2","name":"Second","version":"1"}]}`), nil
				case "/guardrails/gr-1":
					if req.URL.Query().Get("guardrailVersion") != "DRAFT" {
						t.Errorf("expected DRAFT default version, got %q", req.URL.Query().Get("guardrailVersion"))
					}
					return jsonRespP45(http.StatusOK, `{"status":"CREATING","contentPolicy":{"filters":[{"type":"HATE"}]}}`), nil
				case loggingConfigPath:
					return jsonRespP45(http.StatusOK, `{"loggingConfig":{"s3Config":{"bucketName":"logs"},"textDataDeliveryEnabled":true}}`), nil
				default:
					return jsonRespP45(http.StatusNotFound, `{}`), nil
				}
			}),
		},
	}
	sink2 := &captureSinkP45{}
	if err := srcPartial.gatherGuardrails(context.Background(), sink2, at); err != nil {
		t.Fatalf("gatherGuardrails partial: %v", err)
	}
	if len(sink2.obs) != 3 {
		t.Fatalf("expected 3 findings (partial, gr-1, logging), got %d", len(sink2.obs))
	}
	if sink2.obs[0].(model.FindingReport).Severity != model.SeverityLow {
		t.Fatalf("expected partial coverage Low finding, got %+v", sink2.obs[0])
	}
	grFinding := sink2.obs[1].(model.FindingReport)
	if grFinding.Severity != model.SeverityMedium || !strings.Contains(grFinding.Title, "not READY") || !strings.Contains(grFinding.Title, "PROMPT_ATTACK") {
		t.Fatalf("unexpected guardrail gap finding: %+v", grFinding)
	}
	logFinding := sink2.obs[2].(model.FindingReport)
	if logFinding.SubjectKind != subjectBedrockLogging || logFinding.Severity != model.SeverityInfo {
		t.Fatalf("expected logging Info finding, got %+v", logFinding)
	}
}
