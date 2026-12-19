// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func wantStepEditionRefusal(t *testing.T, step string, r resp, wantEdition, wantCapability string) {
	t.Helper()
	errObj, _ := r.body["error"].(map[string]any)
	if r.code != http.StatusForbidden || errObj["code"] != "edition_required" ||
		errObj["edition"] != wantEdition || (wantCapability != "" && errObj["capability"] != wantCapability) {
		t.Fatalf("%s = %d %s; want 403 edition_required naming %s/%s", step, r.code, r.raw, wantEdition, wantCapability)
	}
}

func TestSharedProvidersAccountsAndProfilesEditionGate(t *testing.T) {
	edition := license.EditionBusiness
	m := New(
		WithProviderSecretVault(newFakeVault()),
		WithProviderProbe(&fakeProbe{result: ProviderProbeResult{Models: []string{"claude-sonnet"}}}),
	)
	m.UseExecutionEnvironmentRef("shared-providers-test")
	m.rt.OrganizationKeys = func() error {
		return api.EditionRouteRefusal(edition, http.MethodPost, "/v1/m/sessions/provider-accounts")
	}
	h := newHarness(t, m, func(o *api.Options) {
		o.EditionRouteGate = func(method, pattern string) error {
			return api.EditionRouteRefusal(edition, method, pattern)
		}
	})
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "shared-providers-edition")
	hdr := tenantHdr(tenant)

	// Seed an organization key and a shared profile on it while at Engineer/Business.
	edition = license.EditionEngineer
	orgKeyResp := h.doJSON(http.MethodPost, "/v1/m/sessions/providers", admin, map[string]any{
		"kind": "anthropic", "display_name": "Org Key", "api_key": "sk-ant-org-0123456789", "organization": true,
	}, hdr)
	if orgKeyResp.code != http.StatusCreated {
		t.Fatalf("create org key = %d %s", orgKeyResp.code, orgKeyResp.raw)
	}
	orgKeyRef := orgKeyResp.body["provider_ref"].(string)

	sharedProfResp := h.doJSON(http.MethodPost, "/v1/m/sessions/provider-profiles", admin, map[string]any{
		"driver": "claude", "auth_source": "managed_injection", "provider_record_ref": orgKeyRef,
		"config_home": t.TempDir(), "user_home": t.TempDir(), "display_name": "Org Profile",
	}, hdr)
	if sharedProfResp.code != http.StatusCreated {
		t.Fatalf("create org profile = %d %s", sharedProfResp.code, sharedProfResp.raw)
	}
	sharedProfRef := sharedProfResp.body["profile_ref"].(string)

	// Drop to Community: personal provider operations stay open; org/shared writes refuse with Engineer P5.
	edition = license.EditionCommunity

	personalKey := h.doJSON(http.MethodPost, "/v1/m/sessions/providers", admin, map[string]any{
		"kind": "anthropic", "display_name": "My Key", "api_key": "sk-ant-mine-0123456789",
	}, hdr)
	if personalKey.code != http.StatusCreated {
		t.Fatalf("create personal key in Community = %d %s", personalKey.code, personalKey.raw)
	}
	personalKeyRef := personalKey.body["provider_ref"].(string)
	if r := h.doJSON(http.MethodPatch, "/v1/m/sessions/providers/"+personalKeyRef, admin, map[string]any{"display_name": "My Renamed Key"}, hdr); r.code != http.StatusOK {
		t.Fatalf("patch personal key in Community = %d %s", r.code, r.raw)
	}
	if r := h.doJSON(http.MethodPost, "/v1/m/sessions/providers/"+personalKeyRef+"/test", admin, nil, hdr); r.code != http.StatusOK {
		t.Fatalf("test personal key in Community = %d %s", r.code, r.raw)
	}

	// Org provider record: rename, rotate, re-enable and test are refused; pure disable succeeds (Rule 2.5).
	wantStepEditionRefusal(t, "PATCH org key rename", h.doJSON(http.MethodPatch, "/v1/m/sessions/providers/"+orgKeyRef, admin, map[string]any{"display_name": "Hacked"}, hdr), license.EditionEngineer, "shared_providers")
	wantStepEditionRefusal(t, "PATCH org key api_key", h.doJSON(http.MethodPatch, "/v1/m/sessions/providers/"+orgKeyRef, admin, map[string]any{"api_key": "sk-ant-rot-0123456789"}, hdr), license.EditionEngineer, "shared_providers")
	wantStepEditionRefusal(t, "POST org key test", h.doJSON(http.MethodPost, "/v1/m/sessions/providers/"+orgKeyRef+"/test", admin, nil, hdr), license.EditionEngineer, "shared_providers")
	if r := h.doJSON(http.MethodPatch, "/v1/m/sessions/providers/"+orgKeyRef, admin, map[string]any{"state": "disabled"}, hdr); r.code != http.StatusOK {
		t.Fatalf("PATCH org key pure disable in Community = %d %s; want 200 (Rule 2.5)", r.code, r.raw)
	}
	wantStepEditionRefusal(t, "PATCH org key re-enable", h.doJSON(http.MethodPatch, "/v1/m/sessions/providers/"+orgKeyRef, admin, map[string]any{"state": "active"}, hdr), license.EditionEngineer, "shared_providers")

	// Shared profile & accounts: create on org key, patch, adopt, and metadata patch are refused; pure disable succeeds.
	wantStepEditionRefusal(t, "POST profile on org key", h.doJSON(http.MethodPost, "/v1/m/sessions/provider-profiles", admin, map[string]any{
		"driver": "claude", "auth_source": "managed_injection", "provider_record_ref": orgKeyRef, "display_name": "Blocked",
	}, hdr), license.EditionEngineer, "shared_providers")
	wantStepEditionRefusal(t, "PATCH shared profile rename", h.doJSON(http.MethodPatch, "/v1/m/sessions/provider-profiles/"+sharedProfRef, admin, map[string]any{"display_name": "Blocked"}, hdr), license.EditionEngineer, "shared_providers")
	if r := h.doJSON(http.MethodPatch, "/v1/m/sessions/provider-profiles/"+sharedProfRef, admin, map[string]any{"state": "disabled"}, hdr); r.code != http.StatusOK {
		t.Fatalf("PATCH shared profile pure disable in Community = %d %s; want 200 (Rule 2.5)", r.code, r.raw)
	}
	wantStepEditionRefusal(t, "PATCH shared profile re-enable", h.doJSON(http.MethodPatch, "/v1/m/sessions/provider-profiles/"+sharedProfRef, admin, map[string]any{"state": "active"}, hdr), license.EditionEngineer, "shared_providers")
	wantStepEditionRefusal(t, "POST adopt unowned profile", h.doJSON(http.MethodPost, "/v1/m/sessions/provider-accounts/"+sharedProfRef+"/adopt", admin, map[string]any{"name": "shared-acct"}, hdr), license.EditionEngineer, "shared_providers")
	wantStepEditionRefusal(t, "PATCH unowned account metadata", h.doJSON(http.MethodPatch, "/v1/m/sessions/provider-accounts/"+sharedProfRef, admin, map[string]any{"display_name": "Blocked"}, hdr), license.EditionEngineer, "shared_providers")

	// Governed profile controls (max_data_class) require Business (P11).
	edition = license.EditionEngineer
	wantStepEditionRefusal(t, "POST profile max_data_class at Engineer", h.doJSON(http.MethodPost, "/v1/m/sessions/provider-profiles", admin, map[string]any{
		"driver": "claude", "auth_source": "provider_account_home", "config_home": t.TempDir(), "user_home": t.TempDir(),
		"max_data_class": "confidential", "display_name": "Governed",
	}, hdr), license.EditionBusiness, "prepared-providers")
	wantStepEditionRefusal(t, "PATCH profile max_data_class at Engineer", h.doJSON(http.MethodPatch, "/v1/m/sessions/provider-profiles/"+sharedProfRef, admin, map[string]any{
		"max_data_class": "confidential",
	}, hdr), license.EditionBusiness, "prepared-providers")

	edition = license.EditionBusiness
	if r := h.doJSON(http.MethodPatch, "/v1/m/sessions/provider-profiles/"+sharedProfRef, admin, map[string]any{
		"max_data_class": "confidential",
	}, hdr); r.code != http.StatusOK {
		t.Fatalf("PATCH profile max_data_class at Business = %d %s; want 200", r.code, r.raw)
	}

	// Session work grant: setting a non-empty grant requires Business (P11), while
	// clearing via null, {}, or "" stays open below Business (Rule 2.5).
	var defaultWS model.ID
	if err := h.st.View(context.Background(), tenant, func(sc store.Scope) error {
		ws, err := sc.DefaultWorkspace(context.Background())
		defaultWS = ws.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	workGrant := map[string]any{
		"role": "orchestrator", "workspace_id": defaultWS, "capabilities": []string{"work.read"},
	}

	edition = license.EditionEngineer
	wantStepEditionRefusal(t, "POST profile session_work_grant at Engineer", h.doJSON(http.MethodPost, "/v1/m/sessions/provider-profiles", admin, map[string]any{
		"driver": "claude", "auth_source": "provider_account_home", "config_home": t.TempDir(), "user_home": t.TempDir(),
		"session_work_grant": workGrant, "display_name": "WorkGrantBlocked",
	}, hdr), license.EditionBusiness, "prepared-providers")
	wantStepEditionRefusal(t, "PATCH profile session_work_grant at Engineer", h.doJSON(http.MethodPatch, "/v1/m/sessions/provider-profiles/"+sharedProfRef, admin, map[string]any{
		"session_work_grant": workGrant,
	}, hdr), license.EditionBusiness, "prepared-providers")

	// Set grant under Business, then verify Rule 2.5 clearing with null, {}, and "" succeeds below Business.
	for _, tc := range []struct {
		name    string
		edition string
		clear   any
	}{
		{"clear with null at Engineer", license.EditionEngineer, nil},
		{"clear with empty object at Engineer", license.EditionEngineer, map[string]any{}},
		{"clear with null at Community", license.EditionCommunity, nil},
		{"clear with empty object at Community", license.EditionCommunity, map[string]any{}},
		{"clear with empty string at Community", license.EditionCommunity, ""},
	} {
		edition = license.EditionBusiness
		if r := h.doJSON(http.MethodPatch, "/v1/m/sessions/provider-profiles/"+sharedProfRef, admin, map[string]any{
			"session_work_grant": workGrant,
		}, hdr); r.code != http.StatusOK || r.body["session_work_grant"] == nil {
			t.Fatalf("%s: seed grant at Business = %d %s; want 200 with grant", tc.name, r.code, r.raw)
		}
		edition = tc.edition
		if r := h.doJSON(http.MethodPatch, "/v1/m/sessions/provider-profiles/"+sharedProfRef, admin, map[string]any{
			"session_work_grant": tc.clear,
		}, hdr); r.code != http.StatusOK || r.body["session_work_grant"] != nil {
			t.Fatalf("%s = %d %s; want 200 with cleared session_work_grant", tc.name, r.code, r.raw)
		}
	}
}

func TestSessionsWorkspacesAndRunLaunchEditionGate(t *testing.T) {
	edition := license.EditionBusiness
	runner := &fakeRunner{initSID: "advanced-sessions-conversation"}
	m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(runner), WithCredentialSource(staticCred()))
	h := newHarness(t, m, func(o *api.Options) {
		o.EditionRouteGate = func(method, pattern string) error {
			return api.EditionRouteRefusal(edition, method, pattern)
		}
	})
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "sessions-advanced-edition")
	hdr := tenantHdr(tenant)

	// Seed a non-default department in the store.
	var deptID model.ID
	if err := h.st.Mutate(context.Background(), tenant, func(sc store.Scope) error {
		ws, err := sc.Workspaces().Create(context.Background(), model.Workspace{Name: "Finance", Slug: "finance", Status: model.StatusActive})
		if err != nil {
			return err
		}
		deptID = ws.ID
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// In Community, plain folder registration succeeds while DLP, data_class, retention_days and department binding refuse.
	edition = license.EditionCommunity
	plain := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{
		"name": "Plain", "root_path": t.TempDir(),
	}, hdr)
	if plain.code != http.StatusCreated {
		t.Fatalf("POST plain folder in Community = %d %s; want 201", plain.code, plain.raw)
	}
	wsRef := plain.body["workspace_ref"].(string)

	wantStepEditionRefusal(t, "POST folder with dlp_mode in Community", h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{
		"name": "DLP", "root_path": t.TempDir(), "dlp_mode": "label",
	}, hdr), license.EditionEngineer, "security")
	wantStepEditionRefusal(t, "POST folder with data_class in Community", h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{
		"name": "Classified", "root_path": t.TempDir(), "data_class": "confidential",
	}, hdr), license.EditionBusiness, "compliance")
	wantStepEditionRefusal(t, "POST folder with department in Community", h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{
		"name": "DeptFolder", "root_path": t.TempDir(), "workspace_id": deptID.String(),
	}, hdr), license.EditionBusiness, "departments")

	wantStepEditionRefusal(t, "PATCH folder dlp_mode in Community", h.doJSON(http.MethodPatch, "/v1/m/sessions/workspaces/"+wsRef, admin, map[string]any{
		"dlp_mode": "deny",
	}, hdr), license.EditionEngineer, "security")
	wantStepEditionRefusal(t, "PATCH folder retention_days in Community", h.doJSON(http.MethodPatch, "/v1/m/sessions/workspaces/"+wsRef, admin, map[string]any{
		"retention_days": 30,
	}, hdr), license.EditionBusiness, "compliance")
	wantStepEditionRefusal(t, "PATCH folder data_class in Community", h.doJSON(http.MethodPatch, "/v1/m/sessions/workspaces/"+wsRef, admin, map[string]any{
		"data_class": "confidential",
	}, hdr), license.EditionBusiness, "compliance")

	// Enable DLP and retention under Business, then verify Rule 2.5 clearing works in Community.
	edition = license.EditionBusiness
	if r := h.doJSON(http.MethodPatch, "/v1/m/sessions/workspaces/"+wsRef, admin, map[string]any{
		"dlp_mode": "label", "retention_days": 30, "data_class": "confidential",
	}, hdr); r.code != http.StatusOK {
		t.Fatalf("PATCH folder paid settings at Business = %d %s; want 200", r.code, r.raw)
	}
	edition = license.EditionCommunity
	if r := h.doJSON(http.MethodPatch, "/v1/m/sessions/workspaces/"+wsRef, admin, map[string]any{
		"dlp_mode": "off", "retention_days": 0, "data_class": "",
	}, hdr); r.code != http.StatusOK {
		t.Fatalf("PATCH folder Rule 2.5 clearing in Community = %d %s; want 200", r.code, r.raw)
	}

	// Custom template_id on POST /v1/m/sessions/runs is refused below Engineer.
	profRef := ensureRuntimeTestProfileRef(t, m, tenant)
	wantStepEditionRefusal(t, "POST run with custom template_id in Community", h.doJSON(http.MethodPost, "/v1/m/sessions/runs", admin, map[string]any{
		"provider_profile_ref": profRef, "transport": "stream-json", "template_id": "tpl_custom_fixture",
	}, hdr), license.EditionEngineer, "session-templates")

	// Plain Community run succeeds and own-sessions / empty peers stay Community; same-template refuses below Engineer.
	created := h.doJSON(http.MethodPost, "/v1/m/sessions/runs", admin, map[string]any{
		"provider_profile_ref": profRef, "workspace_ref": wsRef, "transport": "stream-json",
	}, hdr)
	if created.code != http.StatusCreated {
		t.Fatalf("POST plain run in Community = %d %s; want 201", created.code, created.raw)
	}
	runRef := created.body["run_ref"].(string)
	wantStepEditionRefusal(t, "PUT peers same-template in Community", h.doJSON(http.MethodPut, "/v1/m/sessions/runs/"+runRef+"/peers", admin, map[string]any{
		"peers_rule": "same-template",
	}, hdr), license.EditionEngineer, "session-templates")
	if r := h.doJSON(http.MethodPut, "/v1/m/sessions/runs/"+runRef+"/peers", admin, map[string]any{
		"peers_rule": "own-sessions",
	}, hdr); r.code != http.StatusOK {
		t.Fatalf("PUT peers own-sessions in Community = %d %s; want 200", r.code, r.raw)
	}
	if r := h.doJSON(http.MethodPut, "/v1/m/sessions/runs/"+runRef+"/peers", admin, map[string]any{
		"peers": []string{},
	}, hdr); r.code != http.StatusOK {
		t.Fatalf("PUT peers empty list in Community = %d %s; want 200", r.code, r.raw)
	}
}
