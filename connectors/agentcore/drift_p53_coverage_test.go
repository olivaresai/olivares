// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/identitysource"
	"github.com/olivaresai/olivares/connectors/internal/awssig"
	"github.com/olivaresai/olivares/sdk/model"
)

type doerFuncP53 func(*http.Request) (*http.Response, error)

func (f doerFuncP53) Do(req *http.Request) (*http.Response, error) {
	return f(req)
}

type sinkCollectorP53 struct {
	obs []model.Observation
	err error
}

func (s *sinkCollectorP53) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil {
		return s.err
	}
	s.obs = append(s.obs, obs)
	return nil
}

func jsonRespP53(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func newTestSourceP53(region string, fn doerFuncP53) *Source {
	s := New()
	s.region = region
	s.endpoint = "https://agentcore.example.test"
	s.creds = awssig.Creds{AKID: "test-akid", Secret: "test-secret"}
	s.doer = fn
	s.now = func() time.Time { return time.Date(2026, 7, 4, 12, 0, 0, 0, time.UTC) }
	return s
}

func TestDriftPureHelpersAndPolicyStatementTextP53(t *testing.T) {
	if !evaluatorTypeIsCustom("custom_llm") || !evaluatorTypeIsCustom(" CUSTOM ") || evaluatorTypeIsCustom("BUILTIN") {
		t.Fatalf("unexpected evaluatorTypeIsCustom results")
	}
	if got := hashPrefix("short"); got != "short" {
		t.Fatalf("hashPrefix(short) = %q, want short", got)
	}
	if got := hashPrefix("0123456789abcdef"); got != "0123456789ab" {
		t.Fatalf("hashPrefix(long) = %q, want 12-char prefix", got)
	}
	for _, r := range []string{"us-east-1", "eu-west-2", "eu-north-1", "ap-southeast-2", "ap-northeast-1", "us-gov-west-1"} {
		if !guardrailsSupportedRegion(" " + r + " ") {
			t.Fatalf("expected %q to be supported for guardrails", r)
		}
	}
	if guardrailsSupportedRegion("us-west-2") {
		t.Fatalf("expected us-west-2 not in guardrail allowlist")
	}

	at := time.Date(2026, 7, 4, 12, 0, 0, 0, time.UTC)
	hf := healthFinding("agentcore.drift", "1234/us-east-1", "scan failed", errors.New("timeout"), at)
	if hf.Kind != "health" || hf.Severity != model.SeverityMedium || hf.DetailHash == "" || !hf.OccurredAt.Equal(at) {
		t.Fatalf("unexpected healthFinding: %+v", hf)
	}

	cedarPol := policyItem{Definition: policyDefinition{Cedar: json.RawMessage(`{"statement":"permit(principal, action, resource);"}`)}}
	if got := policyStatementText(cedarPol); got != "permit(principal, action, resource);" {
		t.Fatalf("policyStatementText(cedar) = %q", got)
	}
	gaPol := policyItem{Definition: policyDefinition{Policy: json.RawMessage(`{"statement":"when guardrails block"}`)}}
	if got := policyStatementText(gaPol); got != "when guardrails block" {
		t.Fatalf("policyStatementText(policy) = %q", got)
	}
	genPol := policyItem{Definition: policyDefinition{Generated: json.RawMessage(`{"id":"g1"}`)}}
	if got := policyStatementText(genPol); got != "" {
		t.Fatalf("policyStatementText(generated) = %q, want empty", got)
	}
	badPol := policyItem{Definition: policyDefinition{Cedar: json.RawMessage(`{invalid`)}}
	if got := policyStatementText(badPol); got != "" {
		t.Fatalf("policyStatementText(invalid) = %q, want empty", got)
	}
}

func TestGatherDriftAndExportDriftP53(t *testing.T) {
	at := time.Date(2026, 7, 4, 12, 0, 0, 0, time.UTC)
	cleanStmt := "permit(principal, action, resource);"
	cleanDesc := exportMarker("tenant-a", cleanStmt)
	driftedDesc := exportMarker("tenant-a", "permit(principal, action, resource) when { false };")

	s := newTestSourceP53("us-east-1", func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/identities/ListApiKeyCredentialProviders":
			return jsonRespP53(http.StatusOK, `{"credentialProviders":[{"name":"k1","credentialProviderArn":"arn:aws:bedrock-agentcore:us-east-1:111122223333:acps/k1"}]}`), nil
		case "/policy-engines":
			return jsonRespP53(http.StatusOK, `{"policyEngines":[{"policyEngineId":"eng-1","policyEngineArn":"arn:aws:bedrock-agentcore:us-east-1:111122223333:policy-engine/eng-1","name":"e1","status":"ACTIVE"}]}`), nil
		case "/policy-engines/eng-1/policies":
			resp := listPoliciesResponse{
				Policies: []policyItem{
					{Name: "unmanaged_pol", PolicyID: "p0", Description: driftedDesc, Status: "ACTIVE"},
					{Name: "olv_no_marker", PolicyID: "p1", Description: "no marker", Status: "ACTIVE"},
					{
						Name:        "olv_clean",
						PolicyID:    "p2",
						PolicyArn:   "arn:aws:bedrock-agentcore:us-east-1:111122223333:policy/p2",
						Description: cleanDesc,
						Status:      "ACTIVE",
						Definition:  policyDefinition{Cedar: json.RawMessage(`{"statement":"permit(principal, action, resource);"}`)},
					},
					{
						Name:          "olv_drifted_and_failed",
						PolicyID:      "p3",
						PolicyArn:     "arn:aws:bedrock-agentcore:us-east-1:111122223333:policy/p3",
						Description:   driftedDesc,
						Status:        "UPDATE_FAILED",
						StatusReasons: []string{"syntax error"},
						Definition:    policyDefinition{Cedar: json.RawMessage(`{"statement":"forbid(principal, action, resource);"}`)},
					},
				},
			}
			b, _ := json.Marshal(resp)
			return jsonRespP53(http.StatusOK, string(b)), nil
		default:
			return jsonRespP53(http.StatusNotFound, `{}`), nil
		}
	})
	c := s.newClient()

	sink := &sinkCollectorP53{}
	if err := s.gatherDrift(context.Background(), sink, c, at); err != nil {
		t.Fatalf("gatherDrift unexpected error: %v", err)
	}
	if len(sink.obs) != 1 {
		t.Fatalf("gatherDrift emitted %d obs, want 1", len(sink.obs))
	}
	if f, ok := sink.obs[0].(model.FindingReport); !ok || f.Kind != identitysource.FindingLongLivedCredential {
		t.Fatalf("unexpected drift finding: %+v", sink.obs[0])
	}

	sink.obs = nil
	if err := s.gatherExportDrift(context.Background(), sink, c, at); err != nil {
		t.Fatalf("gatherExportDrift unexpected error: %v", err)
	}
	if len(sink.obs) != 2 {
		t.Fatalf("gatherExportDrift emitted %d obs, want 2 (export_drift + export_apply_failed); obs=%+v", len(sink.obs), sink.obs)
	}
	f0, ok0 := sink.obs[0].(model.FindingReport)
	f1, ok1 := sink.obs[1].(model.FindingReport)
	if !ok0 || f0.Kind != "export_drift" || !ok1 || f1.Kind != "export_apply_failed" || f1.Severity != model.SeverityHigh {
		t.Fatalf("unexpected export drift findings: %+v, %+v", sink.obs[0], sink.obs[1])
	}
}

func TestGatherEvaluatorAndOnlineEvaluationPostureP53(t *testing.T) {
	at := time.Date(2026, 7, 4, 12, 0, 0, 0, time.UTC)
	s := newTestSourceP53("us-east-1", func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/evaluators":
			return jsonRespP53(http.StatusOK, `{"evaluators":[
				{"evaluatorId":"e1","evaluatorName":"builtin-bad","evaluatorType":"BUILTIN","status":"FAILED"},
				{"evaluatorId":"e2","evaluatorName":"custom-ok","evaluatorType":"CUSTOM","status":"ACTIVE"},
				{"evaluatorId":"e3","evaluatorArn":"arn:aws:bedrock-agentcore:us-east-1:111:evaluator/e3","evaluatorName":"custom-bad","evaluatorType":"CUSTOM","status":"CREATE_FAILED"}
			]}`), nil
		case "/online-evaluation-configs":
			return jsonRespP53(http.StatusOK, `{"onlineEvaluationConfigs":[
				{"onlineEvaluationConfigId":"c1","onlineEvaluationConfigName":"ok-cfg","status":"ACTIVE","executionStatus":"RUNNING"},
				{"onlineEvaluationConfigId":"c2","onlineEvaluationConfigArn":"arn:aws:bedrock-agentcore:us-east-1:111:oec/c2","onlineEvaluationConfigName":"fail-status","status":"ACTIVE","executionStatus":"FAILED"},
				{"onlineEvaluationConfigId":"c3","onlineEvaluationConfigName":"fail-reason","status":"ACTIVE","executionStatus":"RUNNING","failureReason":"quota exceeded"}
			]}`), nil
		default:
			return jsonRespP53(http.StatusNotFound, `{}`), nil
		}
	})
	c := s.newClient()

	sink := &sinkCollectorP53{}
	if err := s.gatherEvaluatorPosture(context.Background(), sink, c, at); err != nil {
		t.Fatalf("gatherEvaluatorPosture unexpected error: %v", err)
	}
	if len(sink.obs) != 1 {
		t.Fatalf("gatherEvaluatorPosture emitted %d obs, want 1", len(sink.obs))
	}
	if f, ok := sink.obs[0].(model.FindingReport); !ok || f.Kind != "evaluator_unhealthy" || !strings.Contains(f.Title, "custom-bad") {
		t.Fatalf("unexpected evaluator finding: %+v", sink.obs[0])
	}

	sink.obs = nil
	if err := s.gatherOnlineEvaluationPosture(context.Background(), sink, c, at); err != nil {
		t.Fatalf("gatherOnlineEvaluationPosture unexpected error: %v", err)
	}
	if len(sink.obs) != 2 {
		t.Fatalf("gatherOnlineEvaluationPosture emitted %d obs, want 2", len(sink.obs))
	}
	for i, o := range sink.obs {
		if f, ok := o.(model.FindingReport); !ok || f.Kind != "online_evaluation_failed" || f.Severity != model.SeverityMedium {
			t.Fatalf("online eval finding[%d] = %+v, want online_evaluation_failed medium", i, o)
		}
	}
}

func TestGatherGuardrailCoverageP53(t *testing.T) {
	at := time.Date(2026, 7, 4, 12, 0, 0, 0, time.UTC)

	// Unsupported region returns nil without calling HTTP.
	called := false
	sUnsupported := newTestSourceP53("us-west-2", func(_ *http.Request) (*http.Response, error) {
		called = true
		return jsonRespP53(http.StatusInternalServerError, `{}`), nil
	})
	sink := &sinkCollectorP53{}
	if err := sUnsupported.gatherGuardrailCoverage(context.Background(), sink, sUnsupported.newClient(), at); err != nil {
		t.Fatalf("unsupported region unexpected error: %v", err)
	}
	if called || len(sink.obs) != 0 {
		t.Fatalf("unsupported region should be a no-op: called=%v obs=%d", called, len(sink.obs))
	}

	// Supported region: gw-uncovered has targets and no guardrail policy -> finding;
	// gw-covered has a policy union arm containing "when guardrails" -> no finding.
	s := newTestSourceP53("us-east-1", func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/policy-engines":
			return jsonRespP53(http.StatusOK, `{"policyEngines":[
				{"policyEngineId":"eng-plain","policyEngineArn":"arn:eng-plain","name":"plain","status":"ACTIVE"},
				{"policyEngineId":"eng-guard","policyEngineArn":"arn:eng-guard","name":"guard","status":"ACTIVE"}
			]}`), nil
		case "/gateways":
			return jsonRespP53(http.StatusOK, `{"gateways":[
				{"gatewayId":"gw-uncovered","gatewayArn":"arn:gw-uncovered","name":"uncovered"},
				{"gatewayId":"gw-covered","gatewayArn":"arn:gw-covered","name":"covered"}
			]}`), nil
		case "/gateways/gw-uncovered":
			return jsonRespP53(http.StatusOK, `{"gatewayId":"gw-uncovered","policyConfiguration":{"policyEngineArn":"arn:eng-plain"}}`), nil
		case "/gateways/gw-covered":
			return jsonRespP53(http.StatusOK, `{"gatewayId":"gw-covered","policyConfiguration":{"policyEngineArn":"arn:eng-guard"}}`), nil
		case "/gateways/gw-uncovered/targets/", "/gateways/gw-covered/targets/":
			return jsonRespP53(http.StatusOK, `{"items":[{"targetId":"t1","name":"tool"}]}`), nil
		case "/policy-engines/eng-plain/policies":
			return jsonRespP53(http.StatusOK, `{"policies":[{"policyId":"p1","definition":{"cedar":{"statement":"permit(principal, action, resource);"}}}]}`), nil
		case "/policy-engines/eng-guard/policies":
			return jsonRespP53(http.StatusOK, `{"policies":[{"policyId":"p2","definition":{"policy":{"statement":"forbid(principal, action, resource) when guardrails detect pii;"}}}]}`), nil
		default:
			return jsonRespP53(http.StatusNotFound, `{}`), nil
		}
	})

	if err := s.gatherGuardrailCoverage(context.Background(), sink, s.newClient(), at); err != nil {
		t.Fatalf("gatherGuardrailCoverage unexpected error: %v", err)
	}
	if len(sink.obs) != 1 {
		t.Fatalf("gatherGuardrailCoverage emitted %d obs, want 1; obs=%+v", len(sink.obs), sink.obs)
	}
	if f, ok := sink.obs[0].(model.FindingReport); !ok || f.Kind != "gateway_without_guardrails" || f.SubjectRef != "arn:gw-uncovered" {
		t.Fatalf("unexpected guardrail finding: %+v", sink.obs[0])
	}
}
