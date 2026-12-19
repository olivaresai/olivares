// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package googleagent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/httpx"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestReadGatewayInventoryPaginationAndErrorsP36(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := r.URL.Query().Get("pageToken")
		switch r.URL.Path {
		case "/v1/projects/proj-1/locations/us-central1/agentGateways":
			if token == "" {
				_, _ = w.Write([]byte(`{"agentGateways":[{"name":"projects/proj-1/locations/us-central1/agentGateways/gw-1","registries":["reg-1"]}],"nextPageToken":"p2","unreachable":["locations/us-east1"]}`))
				return
			}
			_, _ = w.Write([]byte(`{"agentGateways":[{"name":"projects/proj-1/locations/us-central1/agentGateways/gw-2"}],"nextPageToken":""}`))
		case "/v1/projects/proj-1/locations/europe-west1/agentGateways":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"message":"permission denied"}}`))
		case "/v1/projects/proj-1/locations/asia-east1/agentGateways":
			// Always returns a nextPageToken so maxPages bound triggers.
			_, _ = w.Write([]byte(`{"agentGateways":[{"name":"projects/proj-1/locations/asia-east1/agentGateways/gw-3"}],"nextPageToken":"still-more"}`))
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer srv.Close()

	s := New()
	s.project = "proj-1"
	s.gatewayLocations = []string{"us-central1", "europe-west1", "asia-east1"}
	s.pageSize = 50
	s.maxPages = 2

	client := httpx.New(srv.URL, nil, nil, nil)
	inv, err := s.readGatewayInventory(context.Background(), client)
	if err != nil {
		t.Fatalf("readGatewayInventory: %v", err)
	}
	if len(inv.Gateways) != 4 {
		t.Errorf("gateways = %d, want 4 (2 from us-central1 + 2 bounded from asia-east1)", len(inv.Gateways))
	}
	if len(inv.UnreadableLocations) != 1 || inv.UnreadableLocations[0] != "europe-west1" {
		t.Errorf("UnreadableLocations = %v, want [europe-west1]", inv.UnreadableLocations)
	}
	if len(inv.Unreachable) != 1 || inv.Unreachable[0].Location != "us-central1" {
		t.Errorf("Unreachable = %+v", inv.Unreachable)
	}
	if len(inv.Partials) != 1 || inv.Partials[0].Location != "asia-east1" || inv.Partials[0].Reason != "pagination_bound" {
		t.Errorf("Partials = %+v", inv.Partials)
	}

	// Hard 500 error propagates.
	sErr := New()
	sErr.project = "proj-1"
	sErr.gatewayLocations = []string{"broken-loc"}
	sErr.pageSize = 10
	sErr.maxPages = 2
	if _, err := sErr.readGatewayInventory(context.Background(), client); err == nil {
		t.Error("expected 500 error to propagate from readGatewayInventory")
	}

	// Canceled context fails fast.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, _, err := s.listGateways(ctx, client, "us-central1"); err == nil {
		t.Error("expected error for canceled context in listGateways")
	}
}

func TestGatewayAndCoverageFindingsP36(t *testing.T) {
	now := time.Date(2026, 7, 10, 0, 0, 0, 0, time.UTC)
	var gw agentGateway
	gw.Name = "projects/p/locations/us-central1/agentGateways/main-gw"
	gw.Registries = []string{"projects/p/locations/global/registries/r1"}
	gw.GoogleManaged.GovernedAccessPath = "CLIENT_TO_AGENT"
	gw.SelfManaged.ResourceURI = "https://self.example/gw"

	detail := gatewayPostureDetail(gw, []string{"europe-west1"})
	if !strings.Contains(detail, "self_managed=true") ||
		!strings.Contains(detail, "registries=1") ||
		!strings.Contains(detail, "model_armor_binding=unreadable_at_ga") ||
		!strings.Contains(detail, "locations_unreadable=[europe-west1]") {
		t.Errorf("unexpected gatewayPostureDetail: %q", detail)
	}

	pf := gatewayPostureFinding(gw, nil, now)
	if pf.Kind != findingGatewayPosture || pf.Severity != model.SeverityInfo || !strings.HasSuffix(pf.Title, "main-gw") {
		t.Errorf("unexpected gatewayPostureFinding: %+v", pf)
	}

	nrf := gatewayNoRegistryFinding(gw, nil, now)
	if nrf.Kind != findingGatewayNoRegistry || nrf.Severity != model.SeverityMedium || nrf.DetailHash == pf.DetailHash {
		t.Errorf("unexpected gatewayNoRegistryFinding: %+v", nrf)
	}

	rp := registryPartialFinding(registryPartial{Location: "global", Resource: "agents", Reason: "pagination_bound"}, now)
	if rp.Kind != findingRegistryPartialCoverage || rp.Severity != model.SeverityLow || rp.SubjectRef != "agentregistry/global/agents" {
		t.Errorf("unexpected registryPartialFinding: %+v", rp)
	}

	gp := gatewayPartialFinding(gatewayPartial{Location: "us-central1", Reason: "pagination_bound"}, now)
	if gp.Kind != findingGatewayPartialCoverage || gp.SubjectRef != "agentgateway/us-central1" {
		t.Errorf("unexpected gatewayPartialFinding: %+v", gp)
	}

	gu := gatewayUnreachableFinding(gatewayUnreachable{Location: "global", Unreachable: []string{"loc-a", "loc-b"}}, now)
	if gu.Kind != findingGatewayPartialCoverage || gu.SubjectRef != "agentgateway/global/unreachable" {
		t.Errorf("unexpected gatewayUnreachableFinding: %+v", gu)
	}

	rlp := registryLocationsPartialFinding("proj-1", []string{"europe-west1"}, now)
	if rlp.Kind != findingRegistryPartialCoverage || rlp.SubjectRef != "agentregistry/projects/proj-1/locations" {
		t.Errorf("unexpected registryLocationsPartialFinding: %+v", rlp)
	}
}

func TestGoogleAgentPureHelpersP36(t *testing.T) {
	var e1 reasoningEngine
	e1.Name = "projects/1/locations/us-central1/reasoningEngines/100"
	e1.Spec.IdentityType = identityTypeAgent
	e1.Spec.EffectiveIdentity = "agents.global.org-1.system.id.goog/resources/aiplatform/projects/1/locations/us-central1/reasoningEngines/100"
	if got := engineRosterRef(e1); !strings.HasPrefix(got, scheme) {
		t.Errorf("engineRosterRef agent with effectiveIdentity = %q", got)
	}

	var e2 reasoningEngine
	e2.Name = "projects/1/locations/us-central1/reasoningEngines/200"
	e2.Spec.IdentityType = identityTypeAgent
	if got := engineRosterRef(e2); got != e2.Name {
		t.Errorf("engineRosterRef agent without effectiveIdentity = %q, want %q", got, e2.Name)
	}

	var e3 reasoningEngine
	e3.Name = "projects/1/locations/us-central1/reasoningEngines/300"
	e3.Spec.ServiceAccount = "sa@proj.iam.gserviceaccount.com"
	if got := engineRosterRef(e3); got != e3.Spec.ServiceAccount {
		t.Errorf("engineRosterRef service account = %q", got)
	}

	var e4 reasoningEngine
	e4.Name = "projects/1/locations/us-central1/reasoningEngines/400"
	if got := engineRosterRef(e4); got != e4.Name {
		t.Errorf("engineRosterRef fallback = %q", got)
	}

	if got := reasoningEngineTail("projects/1/locations/us-central1/reasoningEngines/400"); got != "locations/us-central1/reasoningEngines/400" {
		t.Errorf("reasoningEngineTail = %q", got)
	}
	if got := reasoningEngineTail("projects/1/locations/us-central1/other/400"); got != "" {
		t.Errorf("reasoningEngineTail non-engine = %q, want empty", got)
	}
	if got := reasoningEngineTail("no-marker"); got != "" {
		t.Errorf("reasoningEngineTail no-marker = %q, want empty", got)
	}

	if got := formatList([]string{"a", "b"}); got != "[a,b]" {
		t.Errorf("formatList = %q, want [a,b]", got)
	}

	s := New()
	if got := s.locationBase("europe-west1"); got != "https://europe-west1-aiplatform.googleapis.com" {
		t.Errorf("locationBase = %q", got)
	}

	if locs := splitLocations("  "); len(locs) != 1 || locs[0] != defaultLocation {
		t.Errorf("splitLocations empty = %v", locs)
	}
	if locs := splitLocations("us-east1, , europe-west1 "); len(locs) != 2 || locs[0] != "us-east1" || locs[1] != "europe-west1" {
		t.Errorf("splitLocations = %v", locs)
	}
	if csv := splitCSVDefault("", "global"); len(csv) != 1 || csv[0] != "global" {
		t.Errorf("splitCSVDefault = %v", csv)
	}
}
