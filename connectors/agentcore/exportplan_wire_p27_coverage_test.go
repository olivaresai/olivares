// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package agentcore

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/awssig"
)

func p27CedarDef(stmt string) policyDefinition {
	raw, _ := json.Marshal(cedarPolicyBody{Statement: stmt})
	return policyDefinition{Cedar: raw}
}

func p27TestClient(srv *httptest.Server) *client {
	return &client{
		endpoint: srv.URL,
		region:   "us-east-1",
		creds: awssig.Creds{
			AKID:   "AKIAEXAMPLE",
			Secret: "secret-example",
		},
		doer:    srv.Client(),
		now:     func() time.Time { return time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC) },
		timeout: 5 * time.Second,
	}
}

func TestBuildExportPlanAndHelpers_P27Coverage(t *testing.T) {
	stmtKeep := `permit(principal, action, resource);`
	stmtOld := `forbid(principal, action, resource);`
	stmtNew := `permit(principal == AgentCore::OAuthUser::"u1", action, resource);`

	desired := []RenderedPolicy{
		{Name: "olv_create", Statement: stmtNew, Description: exportMarker("t1", stmtNew), EnforcementMode: ""},
		{Name: "olv_keep", Statement: stmtKeep, Description: exportMarker("t1", stmtKeep), EnforcementMode: enforcementModeActive},
		{Name: "olv_update_stmt", Statement: stmtNew, Description: exportMarker("t1", stmtNew), EnforcementMode: enforcementModeActive},
		{Name: "olv_update_mode", Statement: stmtKeep, Description: exportMarker("t1", stmtKeep), EnforcementMode: enforcementModeLogOnly},
	}
	remote := []policyItem{
		{
			PolicyID:        "pol-keep",
			Name:            "olv_keep",
			Description:     exportMarker("t1", stmtKeep),
			EnforcementMode: "", // normalizes to ACTIVE
			Definition:      p27CedarDef(stmtKeep),
		},
		{
			PolicyID:        "pol-upd-stmt",
			Name:            "olv_update_stmt",
			Description:     exportMarker("t1", stmtOld),
			EnforcementMode: enforcementModeActive,
			Definition:      p27CedarDef(stmtOld),
		},
		{
			PolicyID:        "pol-upd-mode",
			Name:            "olv_update_mode",
			Description:     exportMarker("t1", stmtKeep),
			EnforcementMode: enforcementModeActive,
			Definition:      p27CedarDef(stmtKeep),
		},
		{
			PolicyID:        "pol-del",
			Name:            "olv_delete",
			Description:     exportMarker("t1", stmtOld),
			EnforcementMode: enforcementModeLogOnly,
			Definition:      p27CedarDef(stmtOld),
		},
		{
			PolicyID:    "pol-other-tenant",
			Name:        "olv_foreign",
			Description: exportMarker("t2", stmtOld),
			Definition:  p27CedarDef(stmtOld),
		},
		{
			PolicyID:    "pol-unmanaged",
			Name:        "manual_policy",
			Description: "operator created",
			Definition:  p27CedarDef(stmtOld),
		},
	}

	plan := BuildExportPlan("eng-1", "t1", desired, remote)
	if len(plan.Creates) != 1 || plan.Creates[0].Name != "olv_create" || plan.Creates[0].EnforcementMode != enforcementModeActive {
		t.Fatalf("Creates = %+v", plan.Creates)
	}
	if len(plan.Updates) != 2 || plan.Updates[0].Name != "olv_update_mode" || plan.Updates[1].Name != "olv_update_stmt" {
		t.Fatalf("Updates = %+v", plan.Updates)
	}
	if len(plan.Deletes) != 1 || plan.Deletes[0].Name != "olv_delete" || plan.Deletes[0].PolicyID != "pol-del" {
		t.Fatalf("Deletes = %+v", plan.Deletes)
	}
	if len(plan.Unchanged) != 1 || plan.Unchanged[0] != "olv_keep" {
		t.Fatalf("Unchanged = %+v", plan.Unchanged)
	}
	if len(plan.Unmanaged) != 2 || plan.Unmanaged[0] != "manual_policy" || plan.Unmanaged[1] != "olv_foreign" {
		t.Fatalf("Unmanaged = %+v", plan.Unmanaged)
	}

	// Unsupported rows are report-only and must not affect PlanHash.
	unsupported := []UnsupportedItem{
		{Item: ExportItem{Kind: exportKindGrant, Tenant: "t1", SubjectKind: "user", SubjectRef: "u1"}, Reason: reasonTenantWideScope},
		{Item: ExportItem{Kind: exportKindModelAccess, Tenant: "t1", SubjectKind: "role", SubjectRef: "r1"}, Reason: reasonNoGatewayMapping},
	}
	planWithUnsup := BuildExportPlanWithUnsupported("eng-1", "t1", desired, unsupported, remote)
	if planWithUnsup.PlanHash != plan.PlanHash {
		t.Fatalf("PlanHash changed with unsupported items: %q vs %q", planWithUnsup.PlanHash, plan.PlanHash)
	}
	if len(planWithUnsup.Unsupported) != 2 {
		t.Fatalf("len(Unsupported) = %d, want 2", len(planWithUnsup.Unsupported))
	}

	// Helpers: remotePolicyFingerprint, normalizeRemoteEnforcementMode, getCedarPolicyContent.
	if fp := remotePolicyFingerprint(policyItem{Definition: policyDefinition{Generated: json.RawMessage(`{}`)}}); fp != "" {
		t.Errorf("non-cedar fingerprint = %q, want empty", fp)
	}
	if got := normalizeRemoteEnforcementMode("  "); got != enforcementModeActive {
		t.Errorf("normalizeRemoteEnforcementMode(blank) = %q", got)
	}
	if got := normalizeRemoteEnforcementMode(" log_only "); got != enforcementModeLogOnly {
		t.Errorf("normalizeRemoteEnforcementMode(log_only) = %q", got)
	}
	var src Source
	if got := src.getCedarPolicyContent(policyItem{Definition: policyDefinition{Cedar: json.RawMessage(`{bad`)}}); got != "" {
		t.Errorf("invalid cedar JSON content = %q, want empty", got)
	}
	if got := src.getCedarPolicyContent(policyItem{Definition: policyDefinition{Policy: json.RawMessage(`{}`)}}); got != "" {
		t.Errorf("non-cedar content = %q, want empty", got)
	}
}

func TestExportWireOperations_P27Coverage(t *testing.T) {
	if got := policyEnginePoliciesPath("eng/1"); got != "/policy-engines/eng%2F1/policies" {
		t.Fatalf("policyEnginePoliciesPath = %q", got)
	}

	var targetPages, evalPages, onlinePages atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/policy-engines/eng-1/policies":
			_ = json.NewEncoder(w).Encode(policyWriteResponse{PolicyID: "p-created", Status: "ACTIVE"})
		case r.Method == http.MethodPatch && r.URL.Path == "/policy-engines/eng-1/policies/p-1":
			_ = json.NewEncoder(w).Encode(policyWriteResponse{PolicyID: "p-1", Status: "UPDATING"})
		case r.Method == http.MethodDelete && r.URL.Path == "/policy-engines/eng-1/policies/p-1":
			_ = json.NewEncoder(w).Encode(policyWriteResponse{PolicyID: "p-1", Status: "DELETING"})
		case r.Method == http.MethodGet && r.URL.Path == "/gateways/gw-1/targets/":
			if targetPages.Add(1) == 1 {
				_ = json.NewEncoder(w).Encode(listGatewayTargetsResponse{
					Targets:   []gatewayTargetItem{{TargetID: "t-1", Name: "target-1"}},
					NextToken: "tok-2",
				})
				return
			}
			_ = json.NewEncoder(w).Encode(listGatewayTargetsResponse{
				Targets: []gatewayTargetItem{{TargetID: "t-2", Name: "target-2"}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/evaluators":
			if evalPages.Add(1) == 1 {
				_ = json.NewEncoder(w).Encode(listEvaluatorsResponse{
					Evaluators: []evaluatorItem{{EvaluatorID: "ev-1", EvaluatorName: "eval-1"}},
					NextToken:  "ev-next",
				})
				return
			}
			_ = json.NewEncoder(w).Encode(listEvaluatorsResponse{
				Evaluators: []evaluatorItem{{EvaluatorID: "ev-2", EvaluatorName: "eval-2"}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/online-evaluation-configs":
			if onlinePages.Add(1) == 1 {
				_ = json.NewEncoder(w).Encode(listOnlineEvaluationConfigsResponse{
					OnlineEvaluationConfigs: []onlineEvaluationConfigItem{{OnlineEvaluationConfigID: "oc-1"}},
					NextToken:               "oc-next",
				})
				return
			}
			_ = json.NewEncoder(w).Encode(listOnlineEvaluationConfigsResponse{
				OnlineEvaluationConfigs: []onlineEvaluationConfigItem{{OnlineEvaluationConfigID: "oc-2"}},
			})
		default:
			http.Error(w, "unexpected "+r.Method+" "+r.URL.Path, http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := p27TestClient(srv)
	s := &Source{maxPages: 5}
	ctx := context.Background()

	cr, err := createPolicy(ctx, c, "eng-1", createPolicyRequest{
		Name:       "olv_p1",
		Definition: writePolicyDefinition{Cedar: &cedarPolicyBody{Statement: "permit(principal, action, resource);"}},
	})
	if err != nil || cr.PolicyID != "p-created" {
		t.Fatalf("createPolicy = %+v, %v", cr, err)
	}
	ur, err := updatePolicy(ctx, c, "eng-1", "p-1", updatePolicyRequest{
		Description: &updatedDescription{OptionalValue: "updated"},
	})
	if err != nil || ur.Status != "UPDATING" {
		t.Fatalf("updatePolicy = %+v, %v", ur, err)
	}
	dr, err := deletePolicy(ctx, c, "eng-1", "p-1")
	if err != nil || dr.Status != "DELETING" {
		t.Fatalf("deletePolicy = %+v, %v", dr, err)
	}

	targets, err := s.listGatewayTargets(ctx, c, "gw-1")
	if err != nil || len(targets) != 2 {
		t.Fatalf("listGatewayTargets = %+v, %v", targets, err)
	}
	evals, err := s.listEvaluators(ctx, c)
	if err != nil || len(evals) != 2 {
		t.Fatalf("listEvaluators = %+v, %v", evals, err)
	}
	configs, err := s.listOnlineEvaluationConfigs(ctx, c)
	if err != nil || len(configs) != 2 {
		t.Fatalf("listOnlineEvaluationConfigs = %+v, %v", configs, err)
	}

	// sendJSON marshal error path.
	if err := c.sendJSON(ctx, http.MethodPost, "/bad", nil, make(chan int), nil); err == nil || !strings.Contains(err.Error(), "encode POST /bad") {
		t.Fatalf("sendJSON marshal error = %v", err)
	}
}

func TestWireReadPagination_P27Coverage(t *testing.T) {
	var apiKeyPage, pePage, polPage, regPage, recPage, gwPage atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/identities/ListApiKeyCredentialProviders":
			if apiKeyPage.Add(1) == 1 {
				_ = json.NewEncoder(w).Encode(listAPIKeyProvidersResponse{
					CredentialProviders: []apiKeyProviderItem{{Name: "k1"}},
					NextToken:           "n1",
				})
				return
			}
			_ = json.NewEncoder(w).Encode(listAPIKeyProvidersResponse{
				CredentialProviders: []apiKeyProviderItem{{Name: "k2"}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/policy-engines":
			if pePage.Add(1) == 1 {
				_ = json.NewEncoder(w).Encode(listPolicyEnginesResponse{
					PolicyEngines: []policyEngineItem{{PolicyEngineID: "pe-1"}},
					NextToken:     "n1",
				})
				return
			}
			_ = json.NewEncoder(w).Encode(listPolicyEnginesResponse{
				PolicyEngines: []policyEngineItem{{PolicyEngineID: "pe-2"}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/policy-engines/pe-1/policies":
			if polPage.Add(1) == 1 {
				_ = json.NewEncoder(w).Encode(listPoliciesResponse{
					Policies:  []policyItem{{PolicyID: "pol-1"}},
					NextToken: "n1",
				})
				return
			}
			_ = json.NewEncoder(w).Encode(listPoliciesResponse{
				Policies: []policyItem{{PolicyID: "pol-2"}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/registries":
			if regPage.Add(1) == 1 {
				_ = json.NewEncoder(w).Encode(listRegistriesResponse{
					Registries: []registryItem{{RegistryID: "reg-1"}},
					NextToken:  "n1",
				})
				return
			}
			_ = json.NewEncoder(w).Encode(listRegistriesResponse{
				Registries: []registryItem{{RegistryID: "reg-2"}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/registries/reg-1/records":
			if recPage.Add(1) == 1 {
				_ = json.NewEncoder(w).Encode(listRegistryRecordsResponse{
					Records:   []registryRecordItem{{RecordID: "rec-1"}},
					NextToken: "n1",
				})
				return
			}
			_ = json.NewEncoder(w).Encode(listRegistryRecordsResponse{
				Records: []registryRecordItem{{RecordID: "rec-2"}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/gateways":
			if gwPage.Add(1) == 1 {
				_ = json.NewEncoder(w).Encode(listGatewaysResponse{
					Gateways:  []gatewayItem{{GatewayID: "gw-1"}},
					NextToken: "n1",
				})
				return
			}
			_ = json.NewEncoder(w).Encode(listGatewaysResponse{
				Gateways: []gatewayItem{{GatewayID: "gw-2"}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/gateways/gw-1":
			_ = json.NewEncoder(w).Encode(getGatewayResponse{
				GatewayID: "gw-1",
				PolicyConfig: &gatewayPolicyConfig{
					PolicyEngineArn: "arn:aws:bedrock-agentcore:us-east-1:123456789012:policy-engine/pe-1",
					EnforcementMode: "ACTIVE",
				},
			})
		default:
			http.Error(w, "unexpected "+r.Method+" "+r.URL.Path, http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := p27TestClient(srv)
	s := &Source{maxPages: 5}
	ctx := context.Background()

	if keys, err := s.listAPIKeyProviders(ctx, c); err != nil || len(keys) != 2 {
		t.Fatalf("listAPIKeyProviders = %d, %v", len(keys), err)
	}
	if engines, err := s.listPolicyEngines(ctx, c); err != nil || len(engines) != 2 {
		t.Fatalf("listPolicyEngines = %d, %v", len(engines), err)
	}
	if pols, err := s.listEnginePolicies(ctx, c, "pe-1"); err != nil || len(pols) != 2 {
		t.Fatalf("listEnginePolicies = %d, %v", len(pols), err)
	}
	if regs, err := s.listRegistries(ctx, c); err != nil || len(regs) != 2 {
		t.Fatalf("listRegistries = %d, %v", len(regs), err)
	}
	if recs, err := s.listRegistryRecords(ctx, c, "reg-1"); err != nil || len(recs) != 2 {
		t.Fatalf("listRegistryRecords = %d, %v", len(recs), err)
	}
	if gws, err := s.listGateways(ctx, c); err != nil || len(gws) != 2 {
		t.Fatalf("listGateways = %d, %v", len(gws), err)
	}
	if gw, err := s.getGateway(ctx, c, "gw-1"); err != nil || gw.PolicyConfig == nil || gw.PolicyConfig.EnforcementMode != "ACTIVE" {
		t.Fatalf("getGateway = %+v, %v", gw, err)
	}

	// Canceled context stops pagination immediately.
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.listRegistries(cctx, c); err == nil {
		t.Fatal("expected error on canceled context")
	}
}
