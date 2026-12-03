// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package approvalcore

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

func TestCommunityBridgeNeverAuthorizesEmergencyGrant(t *testing.T) {
	tenant := model.TenantID("tenant-community-edition")
	cred := ServiceCred{Tenant: tenant, TenantStr: tenant.String(), Token: "synthetic-proposer", ExpiresIn: 3600}
	b := NewWithCreds(map[model.TenantID]ServiceCred{tenant: cred}, time.Now, slog.New(slog.NewTextHandler(io.Discard, nil)))
	emergencyCalls := 0
	subject := EncodeSubjectRef("api", "plan")
	// A peer exposes an active grant. When break-glass hooks are nil, the core bridge must not request or
	// trust that authority, even when its configured handler offers it.
	b.UseHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/m/governance/approvals":
			w.WriteHeader(http.StatusCreated)
			io.WriteString(w, `{"id":"appr-1","status":"pending","action":"deploy.apply","subject_kind":"service","subject_ref":"`+subject+`"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/m/governance/approvals/appr-1":
			io.WriteString(w, `{"id":"appr-1","status":"pending","action":"deploy.apply","subject_kind":"service","subject_ref":"`+subject+`"}`)
		case strings.HasPrefix(r.URL.Path, "/v1/m/governance/approvals"):
			io.WriteString(w, `{"items":[],"has_more":false}`)
		case r.URL.Path == "/v1/m/governance/breakglass/consume":
			emergencyCalls++
			io.WriteString(w, `{"granted":true,"grant":"historic-emergency"}`)
		case r.URL.Path == "/v1/m/governance/breakglass/historic-emergency":
			emergencyCalls++
			io.WriteString(w, `{"status":"active"}`)
		default:
			t.Errorf("unexpected peer request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	ctx := context.Background()
	ref, st, _, gerr := b.GateOnce(ctx, tenant, "deploy.apply", "service", "api", "plan", "r", "u")
	if gerr != nil || st != Pending || ref != "appr-1" {
		t.Errorf("Core bridge with pending approval returned ref=%q status=%q err=%v; want Pending", ref, st, gerr)
	}
	status, bound, err := b.Status(ctx, tenant, BreakGlassRef("historic-emergency", "plan"), "plan")
	if err != nil || status != Expired || bound != "plan" {
		t.Errorf("Core bridge historic break-glass reference: status=%q bound=%q err=%v", status, bound, err)
	}
	if emergencyCalls != 0 {
		t.Errorf("Core bridge sent %d emergency authorization requests; want zero", emergencyCalls)
	}
}
