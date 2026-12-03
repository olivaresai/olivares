// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

const workspaceEntityProbePermission auth.Permission = "workspaceprobe:target:write" //nolint:unused // used by cmd/olivares/communicationlineageauthority_http_test.go (//go:build enterprise)
const workspaceEntityProbeAction auth.CedarAction = "workspaceprobe:prepare"         //nolint:unused // used by enterprise overlay cmd-overlay/olivares/coreentity_resolver_authorization_enterprise_test.go

type workspaceEntityProbe struct{} //nolint:unused // used by enterprise overlay cmd-overlay/olivares/coreentity_resolver_authorization_enterprise_test.go

func (workspaceEntityProbe) APINamespace() string { return "workspaceprobe" } //nolint:unused // used by enterprise overlay cmd-overlay/olivares/erasurecensus_addon_ids_enterprise_test.go
func (workspaceEntityProbe) Permissions() []auth.Permission { //nolint:unused // used by cmd/olivares/communicationlineageauthority_http_test.go (//go:build enterprise)
	return []auth.Permission{workspaceEntityProbePermission}
}
func (workspaceEntityProbe) Actions() []auth.CedarAction { //nolint:unused // used by cmd/olivares/hitl_origination_test.go (//go:build enterprise)
	return []auth.CedarAction{workspaceEntityProbeAction}
}
func workspaceEntityProbeMetadata() api.RouteMetadata { //nolint:unused // used by cmd/olivares/capabilitynondisclosure_http_test.go (//go:build enterprise)
	return api.RouteMetadata{
		RouteMetadata: auth.RouteMetadata{
			CedarAction: string(workspaceEntityProbeAction), RequireScopedGrant: true, MinimumAAL: auth.AAL3,
		},
		CoreKind: api.CoreKindWorkspace, IDParam: "workspace_id", ResourceKind: "workspace",
		ConcealDeniedAsNotFound: true,
	}
}
func (workspaceEntityProbe) APIRoutes(reg api.RouteRegistrar) { //nolint:unused // used by cmd/olivares/capabilitynondisclosure_http_test.go (//go:build enterprise)
	governed, ok := reg.(interface {
		HandlePolicy(string, string, auth.Permission, api.RouteMetadata, api.ModuleHandler)
	})
	if !ok {
		panic("workspace probe requires governed route registration")
	}
	governed.HandlePolicy(http.MethodPost, "/workspaces/{workspace_id}/probe", workspaceEntityProbePermission,
		workspaceEntityProbeMetadata(), func(w http.ResponseWriter, _ *http.Request, mc api.ModuleContext) {
			question := auth.Request{
				Principal: mc.Principal, Tenant: mc.Tenant, Permission: workspaceEntityProbePermission,
				Resource: mc.Resource, Route: workspaceEntityProbeMetadata().RouteMetadata,
			}
			if !mc.Authorization.VerifyFor(time.Now(), question) {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{
				"tenant": mc.Tenant.String(), "workspace": mc.Resource.WorkspaceID.String(), "id": mc.Resource.ID,
			})
		})
}

// The resolver under test is the engine's production resolver. The route's
// principal, AAL3 elevation, scoped grants and witness all come from the real
// authenticated HTTP estate; no authority producer is replaced.

// requirePasskeyStepUpForTest turns on the strictest administrative step-up
// policy (passkey) for an estate, the behavior before the policy existed.
func requirePasskeyStepUpForTest(t *testing.T, st store.Store, a *auth.Authenticator) { //nolint:unused // used by enterprise overlay cmd-overlay/olivares/capabilitynondisclosure_http_authorization_enterprise_test.go
	t.Helper()
	ctx := context.Background()
	if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
		_, err := as.AuthPolicy().Create(ctx, model.AuthPolicy{AdminStepUp: auth.StepUpPasskey})
		return err
	}); err != nil {
		t.Fatalf("require passkey step-up: %v", err)
	}
	a.ReloadStepUp()
}
