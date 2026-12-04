// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	schemamodels "github.com/olivaresai/olivares/modules/schema/models"
)

// A Community build carries only the models module's key references (modelsStandIn, EDITIONS
// P7). The shared sessions client still names the module's model-access read
// (web/src/lib/api/sessions/api.ts withheldModels), which the console asks only while the
// models module is on (useModuleOn('models'), web/src/features/agentops/model-withheld.ts);
// this build answers the rest of the namespace with the edition refusal.
func init() {
	consoleEditionSeams = append(consoleEditionSeams, consoleSeam{
		Method: "GET", Path: "/v1/m/models/model-access",
		Reason: "the models module (EDITIONS P7, Engineer) is not in this build: the console reads the withheld models only while that module is on",
		Owner:  "Models",
	})
}

// TestModelsStandInServesKeyRefsAndRefusesPaidRoutes verifies EDITIONS.md P7 in
// Community: GET /v1/m/models/keys lists stored masked key references (and filters
// them by ref_kind, provider_ref and status), while POST /v1/m/models/keys and every
// other route under /v1/m/models return 403 edition_required naming Engineer.
func TestModelsStandInServesKeyRefsAndRefusesPaidRoutes(t *testing.T) {
	h, arm := communityGateHarness(t)
	arm()

	if err := h.st.Mutate(t.Context(), model.TenantID(h.tenantA), func(sc store.Scope) error {
		repo, err := sc.Ext(schemamodels.KeyRefKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(t.Context(), model.Record{
			schemamodels.ColRefKind:     "api_key",
			schemamodels.ColProviderRef: "anthropic",
			schemamodels.ColExtID:       "key-ext-1",
			schemamodels.ColKeyName:     "primary",
			schemamodels.ColKeyStatus:   "active",
			schemamodels.ColHint:        "sk-ant-…AbCd",
		})
		return err
	}); err != nil {
		t.Fatalf("seed key_ref: %v", err)
	}

	code, raw := h.req(http.MethodGet, "/v1/m/models/keys?ref_kind=api_key&provider_ref=anthropic&status=active", h.adminToken, h.tenantA, nil)
	if code != http.StatusOK {
		t.Fatalf("GET /v1/m/models/keys = %d %s, want 200", code, raw)
	}
	var list struct {
		Items []standInKeyRefDTO `json:"items"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		t.Fatalf("decode /v1/m/models/keys: %v (%s)", err, raw)
	}
	if len(list.Items) != 1 || list.Items[0].ExtID != "key-ext-1" || list.Items[0].Hint != "sk-ant-…AbCd" {
		t.Fatalf("GET /v1/m/models/keys items = %+v, want seeded api_key", list.Items)
	}

	for _, c := range []struct {
		method, path string
		body         any
	}{
		{http.MethodPost, "/v1/m/models/keys", map[string]any{"ref_kind": "api_key", "provider_ref": "anthropic", "ext_id": "new"}},
		{http.MethodGet, "/v1/m/models/catalog", nil},
		{http.MethodGet, "/v1/m/models/routing-policies", nil},
		{http.MethodPost, "/v1/m/models/routing-policies", map[string]any{"name": "new"}},
		{http.MethodGet, "/v1/m/models/availability", nil},
	} {
		code, raw := h.req(c.method, c.path, h.adminToken, h.tenantA, c.body)
		wantEditionRefusal(t, c.method, c.path, code, raw, "models", "Model management is part of Olivares AI Engineer.")
	}
}
