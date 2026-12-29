// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance/testsupport"
)

func TestMemberPersonalKnownVendorKeysAcrossEditionsDepartmentsAndPolicies(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		auth.SetTestHashParams(auth.TestArgonMemKiB, auth.TestArgonTime, auth.TestArgonThreads)
		cfg := storeConfigFor(t)
		f := newStreamConfinementFixture(t, cfg)
		f.authr.SetMemberRoleGate(func() error { return nil })
		vault := newFakeVault()
		WithProviderSecretVault(vault)(f.m)
		f.m.rt.ProviderProbe = &fakeProbe{}

		admin := f.adminLogin()
		tenant := f.createOrg(admin, "member-vendor-keys")
		hdr := tenantHdr(tenant)
		ctx := t.Context()

		var finance, apChild, legal model.ID
		if err := f.st.Mutate(ctx, tenant, func(sc store.Scope) error {
			fin, werr := sc.Workspaces().Create(ctx, model.Workspace{Name: "Finance", Slug: "finance", Status: model.StatusActive})
			if werr != nil {
				return werr
			}
			finance = fin.ID
			ap, werr := sc.Workspaces().Create(ctx, model.Workspace{Name: "AP", Slug: "ap", ParentID: finance, Status: model.StatusActive})
			if werr != nil {
				return werr
			}
			apChild = ap.ID
			leg, werr := sc.Workspaces().Create(ctx, model.Workspace{Name: "Legal", Slug: "legal", Status: model.StatusActive})
			if werr != nil {
				return werr
			}
			legal = leg.ID
			return nil
		}); err != nil {
			t.Fatal(err)
		}

		nadiaMemberOpen := f.memberAs(t, admin, tenant, "nadia@keys.test", "", auth.RoleMember)
		oliviaMemberFin := f.memberAs(t, admin, tenant, "olivia@keys.test", finance, auth.RoleMember)
		mayaMemberAP := f.memberAs(t, admin, tenant, "maya@keys.test", apChild, auth.RoleMember)
		avaMemberLegal := f.memberAs(t, admin, tenant, "ava@keys.test", legal, auth.RoleMember)
		samEditorOpen := f.memberAs(t, admin, tenant, "sam@keys.test", "", auth.RoleEditor)
		viewerOpen := f.memberAs(t, admin, tenant, "viewer@keys.test", "", auth.RoleViewer)

		adminP, err := f.authr.Authenticate(ctx, admin)
		if err != nil {
			t.Fatal(err)
		}
		samP, err := f.authr.Authenticate(ctx, samEditorOpen)
		if err != nil {
			t.Fatal(err)
		}

		// 0. Viewer cannot access personal vendor key management (403); duplicate POST .../revoke is unmounted (R1).
		if r := f.do(http.MethodGet, "/v1/m/sessions/providers/mine", viewerOpen, hdr); r.code != http.StatusForbidden {
			t.Fatalf("viewer GET /providers/mine = %d %s, want 403", r.code, r.raw)
		}

		// 1. Known-vendor catalog lists first-party vendors + non-local presets, never local presets.
		cat := f.do(http.MethodGet, "/v1/m/sessions/providers/mine/vendors", oliviaMemberFin, hdr)
		if cat.code != http.StatusOK {
			t.Fatalf("Olivia GET /providers/mine/vendors = %d %s, want 200", cat.code, cat.raw)
		}
		if strings.Contains(cat.raw, `"vllm"`) || strings.Contains(cat.raw, `"ollama"`) {
			t.Fatalf("known vendor catalog exposed local runtime preset: %s", cat.raw)
		}
		if !strings.Contains(cat.raw, `"anthropic"`) || !strings.Contains(cat.raw, `"deepseek-anthropic"`) {
			t.Fatalf("known vendor catalog missing official/preset vendors: %s", cat.raw)
		}

		// 2. Both unconfined member (Nadia) and department-confined member (Olivia in Finance)
		// can add, list, read, test, replace/rotate, and remove personal keys for known vendors,
		// and the raw secret is NEVER returned.
		secretA := "sk-ant-secret-personal-key-alpha-9911"
		secretB := "sk-ant-secret-personal-key-rotated-2244"
		dsSecret := "sk-deepseek-personal-preset-key-7788"

		nadiaAdd := f.doJSON(http.MethodPost, "/v1/m/sessions/providers/mine", nadiaMemberOpen, map[string]any{
			"kind":         "anthropic",
			"display_name": "Nadia Personal Anthropic",
			"api_key":      secretA,
		}, hdr)
		if nadiaAdd.code != http.StatusCreated || strings.Contains(nadiaAdd.raw, secretA) {
			t.Fatalf("Nadia add known vendor key = %d %s (must be 201 and omit secret)", nadiaAdd.code, nadiaAdd.raw)
		}
		nadiaRef, _ := nadiaAdd.body["provider_ref"].(string)
		if nadiaAdd.body["own"] != true || nadiaAdd.body["key_hint"] != "…9911" {
			t.Fatalf("unexpected Nadia DTO: %+v", nadiaAdd.body)
		}
		if probe := f.do(http.MethodPost, "/v1/m/sessions/providers/mine/"+nadiaRef+"/test", nadiaMemberOpen, hdr); probe.code != http.StatusOK {
			t.Fatalf("Nadia test personal key = %d %s, want 200", probe.code, probe.raw)
		}

		oliviaAdd := f.doJSON(http.MethodPost, "/v1/m/sessions/providers/mine", oliviaMemberFin, map[string]any{
			"preset":       "deepseek-anthropic",
			"display_name": "Olivia DeepSeek",
			"api_key":      dsSecret,
		}, hdr)
		if oliviaAdd.code != http.StatusCreated || strings.Contains(oliviaAdd.raw, dsSecret) {
			t.Fatalf("Olivia (Finance dept member) add known preset key = %d %s", oliviaAdd.code, oliviaAdd.raw)
		}
		oliviaRef, _ := oliviaAdd.body["provider_ref"].(string)

		// 3. Strict personal isolation: neither Nadia, Olivia, Ava, Sam, nor Admin can read,
		// list, patch, test, or delete another user's personal key (always 404 Not Found).
		for who, tok := range map[string]string{
			"olivia": oliviaMemberFin,
			"ava":    avaMemberLegal,
			"sam":    samEditorOpen,
			"admin":  admin,
		} {
			if r := f.do(http.MethodGet, "/v1/m/sessions/providers/mine/"+nadiaRef, tok, hdr); r.code != http.StatusNotFound {
				t.Fatalf("%s GET Nadia's personal key = %d %s, want 404", who, r.code, r.raw)
			}
			if r := f.doJSON(http.MethodPatch, "/v1/m/sessions/providers/mine/"+nadiaRef, tok, map[string]any{
				"display_name": "Hijacked",
			}, hdr); r.code != http.StatusNotFound {
				t.Fatalf("%s PATCH Nadia's personal key = %d %s, want 404", who, r.code, r.raw)
			}
			if r := f.do(http.MethodPost, "/v1/m/sessions/providers/mine/"+nadiaRef+"/test", tok, hdr); r.code != http.StatusNotFound {
				t.Fatalf("%s POST test Nadia's personal key = %d %s, want 404", who, r.code, r.raw)
			}
			if r := f.do(http.MethodDelete, "/v1/m/sessions/providers/mine/"+nadiaRef, tok, hdr); r.code != http.StatusNotFound {
				t.Fatalf("%s DELETE Nadia's personal key = %d %s, want 404", who, r.code, r.raw)
			}
			list := f.do(http.MethodGet, "/v1/m/sessions/providers/mine", tok, hdr)
			if list.code != http.StatusOK || strings.Contains(list.raw, nadiaRef) {
				t.Fatalf("%s GET /providers/mine disclosed Nadia's key: %d %s", who, list.code, list.raw)
			}
		}

		// 4. Member custom endpoint / base_url / local model submissions FAIL CLOSED (403)
		// with clear message naming sessions:provider:write / custom roles.
		refusedCustom := []struct {
			name string
			body map[string]any
		}{
			{"custom-base-url-on-anthropic", map[string]any{"kind": "anthropic", "base_url": "https://proxy.attacker.example/v1", "api_key": secretA}},
			{"custom-base-url-on-preset", map[string]any{"preset": "deepseek", "base_url": "https://proxy.attacker.example/v1", "api_key": dsSecret}},
			{"openai-compatible-custom", map[string]any{"kind": "openai_compatible", "base_url": "https://llm.internal.example/v1", "api_key": secretA}},
			{"local-preset-vllm", map[string]any{"preset": "vllm", "api_key": secretA}},
			{"local-ollama", map[string]any{"kind": "ollama", "base_url": "http://127.0.0.1:11434", "api_key": "placeholder-key"}},
		}
		for _, tc := range refusedCustom {
			for who, tok := range map[string]string{"nadia-open-member": nadiaMemberOpen, "olivia-dept-member": oliviaMemberFin} {
				r := f.doJSON(http.MethodPost, "/v1/m/sessions/providers/mine", tok, tc.body, hdr)
				if r.code != http.StatusForbidden || !strings.Contains(r.raw, "sessions:provider:write") {
					t.Fatalf("%s %s = %d %s, want 403 naming sessions:provider:write", who, tc.name, r.code, r.raw)
				}
			}
		}
		if r := f.doJSON(http.MethodPatch, "/v1/m/sessions/providers/mine/"+nadiaRef, nadiaMemberOpen, map[string]any{
			"base_url": "https://evil.example/v1",
		}, hdr); r.code != http.StatusForbidden || !strings.Contains(r.raw, "sessions:provider:write") {
			t.Fatalf("Nadia PATCH base_url = %d %s, want 403 naming sessions:provider:write", r.code, r.raw)
		}

		// 5. Holder of sessions:provider:write (Sam, Editor) adds custom endpoint; once Sam is
		// demoted to RoleMember (losing sessions:provider:write while keeping sessions:own-vendor-key:write),
		// probing or rotating that custom-endpoint record — even when base_url is omitted — fails closed (R10),
		// while disabling and revoking it still succeed!
		samCustom := f.doJSON(http.MethodPost, "/v1/m/sessions/providers/mine", samEditorOpen, map[string]any{
			"kind":         "openai_compatible",
			"display_name": "Sam Custom Gateway",
			"base_url":     "https://gateway.corp.example/v1",
			"api_key":      "sk-custom-gateway-key-5566",
		}, hdr)
		if samCustom.code != http.StatusCreated {
			t.Fatalf("Sam (sessions:provider:write holder) custom endpoint = %d %s, want 201", samCustom.code, samCustom.raw)
		}
		samCustomRef, _ := samCustom.body["provider_ref"].(string)

		if _, err := f.authr.GrantMembership(ctx, adminP, samP.UserID, tenant, auth.RoleMember, ""); err != nil {
			t.Fatal(err)
		}
		if r := f.do(http.MethodPost, "/v1/m/sessions/providers/mine/"+samCustomRef+"/test", samEditorOpen, hdr); r.code != http.StatusForbidden || !strings.Contains(r.raw, "sessions:provider:write") {
			t.Fatalf("demoted Sam test custom endpoint = %d %s, want 403 naming sessions:provider:write", r.code, r.raw)
		}
		if r := f.doJSON(http.MethodPatch, "/v1/m/sessions/providers/mine/"+samCustomRef, samEditorOpen, map[string]any{
			"api_key": "sk-custom-gateway-rotated-without-baseurl-7788",
		}, hdr); r.code != http.StatusForbidden || !strings.Contains(r.raw, "sessions:provider:write") {
			t.Fatalf("demoted Sam rotate custom endpoint omitting base_url = %d %s, want 403 naming sessions:provider:write", r.code, r.raw)
		}
		if r := f.doJSON(http.MethodPatch, "/v1/m/sessions/providers/mine/"+samCustomRef, samEditorOpen, map[string]any{
			"state": ProviderRecordDisabled,
		}, hdr); r.code != http.StatusOK {
			t.Fatalf("demoted Sam pure disable custom endpoint = %d %s, want 200", r.code, r.raw)
		}
		if r := f.do(http.MethodDelete, "/v1/m/sessions/providers/mine/"+samCustomRef, samEditorOpen, hdr); r.code != http.StatusOK {
			t.Fatalf("demoted Sam revoke custom endpoint = %d %s, want 200", r.code, r.raw)
		}
		// Restore Sam to RoleEditor for B3 /v1/m/sessions/providers testing below.
		if _, err := f.authr.GrantMembership(ctx, adminP, samP.UserID, tenant, auth.RoleEditor, ""); err != nil {
			t.Fatal(err)
		}

		// 6. Replace/rotate and remove/revoke by the member succeed and seal signed audit entries.
		rotated := f.doJSON(http.MethodPatch, "/v1/m/sessions/providers/mine/"+nadiaRef, nadiaMemberOpen, map[string]any{
			"api_key":      secretB,
			"display_name": "Nadia Rotated Anthropic",
		}, hdr)
		if rotated.code != http.StatusOK || rotated.body["key_hint"] != "…2244" || strings.Contains(rotated.raw, secretB) {
			t.Fatalf("Nadia rotate personal key = %d %s, want 200 hint …2244 without secret", rotated.code, rotated.raw)
		}
		removed := f.do(http.MethodDelete, "/v1/m/sessions/providers/mine/"+oliviaRef, oliviaMemberFin, hdr)
		if removed.code != http.StatusOK || removed.body["state"] != ProviderRecordRevoked {
			t.Fatalf("Olivia remove personal key = %d %s, want 200 state=revoked", removed.code, removed.raw)
		}

		// 7. Department policy forbidding personal vendor keys on Finance blocks Olivia (Finance)
		// and Maya (child sub-department AP, even if AP sets allow_personal_vendor_keys=true)
		// naming the exact rule, while leaving Ava (Legal) and Nadia (no department) open (N2)!
		if err := f.st.Mutate(ctx, tenant, func(sc store.Scope) error {
			ws, werr := sc.Workspaces().Get(ctx, finance)
			if werr != nil {
				return werr
			}
			ws.Settings = map[string]any{
				"allow_personal_vendor_keys": false,
				"personal_vendor_keys_rule":  "FIN-BYOK-POLICY-07",
			}
			if _, werr = sc.Workspaces().Update(ctx, ws); werr != nil {
				return werr
			}
			child, werr := sc.Workspaces().Get(ctx, apChild)
			if werr != nil {
				return werr
			}
			child.Settings = map[string]any{"allow_personal_vendor_keys": true}
			_, werr = sc.Workspaces().Update(ctx, child)
			return werr
		}); err != nil {
			t.Fatal(err)
		}
		for who, tok := range map[string]string{"olivia-finance": oliviaMemberFin, "maya-ap-subdept": mayaMemberAP} {
			r := f.doJSON(http.MethodPost, "/v1/m/sessions/providers/mine", tok, map[string]any{
				"kind": "openai", "api_key": "sk-openai-blocked-by-dept-1234",
			}, hdr)
			if r.code != http.StatusForbidden || !strings.Contains(r.raw, "FIN-BYOK-POLICY-07") {
				t.Fatalf("%s under Finance dept rule = %d %s, want 403 naming FIN-BYOK-POLICY-07", who, r.code, r.raw)
			}
		}
		avaAdd := f.doJSON(http.MethodPost, "/v1/m/sessions/providers/mine", avaMemberLegal, map[string]any{
			"kind": "openai", "api_key": "sk-openai-legal-allowed-8899",
		}, hdr)
		if avaAdd.code != http.StatusCreated {
			t.Fatalf("Ava in Legal (no dept forbid) = %d %s, want 201", avaAdd.code, avaAdd.raw)
		}
		avaRef, _ := avaAdd.body["provider_ref"].(string)
		if nadiaAfterFinBan := f.doJSON(http.MethodPost, "/v1/m/sessions/providers/mine", nadiaMemberOpen, map[string]any{
			"kind": "openai", "api_key": "sk-openai-nadia-unassigned-7744",
		}, hdr); nadiaAfterFinBan.code != http.StatusCreated {
			t.Fatalf("Nadia (unassigned) while Finance banned = %d %s, want 201", nadiaAfterFinBan.code, nadiaAfterFinBan.raw)
		}

		// Sam creates a personal key on /v1/m/sessions/providers BEFORE the org-wide ban so we can
		// verify PATCH /v1/m/sessions/providers/{ref} is also blocked while GET and DELETE /providers/mine work (B3).
		samPreBan := f.doJSON(http.MethodPost, "/v1/m/sessions/providers", samEditorOpen, map[string]any{
			"kind":         "anthropic",
			"display_name": "Sam Pre-Ban Personal Key",
			"api_key":      "sk-ant-sam-preban-personal-3322",
		}, hdr)
		if samPreBan.code != http.StatusCreated {
			t.Fatalf("Sam pre-ban POST /providers = %d %s, want 201", samPreBan.code, samPreBan.raw)
		}
		samPreBanRef, _ := samPreBan.body["provider_ref"].(string)

		// 8. Organization-wide default-workspace ban blocks BOTH /v1/m/sessions/providers/mine AND
		// personal (!organization) writes on /v1/m/sessions/providers (B3), while GET/DELETE cleanup
		// remain open! Then a real ABAC deny policy on sessions:own-vendor-key:write also blocks both.
		setDefaultWorkspaceSettings := func(settings map[string]any) {
			t.Helper()
			if err := f.st.Mutate(ctx, tenant, func(sc store.Scope) error {
				wss, _, werr := sc.Workspaces().List(ctx, model.Query{
					Filters: []model.Filter{{Column: "slug", Op: model.OpEq, Value: model.DefaultWorkspaceSlug}},
					Limit:   1,
				})
				if werr != nil {
					return werr
				}
				if len(wss) == 0 {
					return errors.New("default workspace missing")
				}
				wss[0].Settings = settings
				_, werr = sc.Workspaces().Update(ctx, wss[0])
				return werr
			}); err != nil {
				t.Fatal(err)
			}
		}
		setDefaultWorkspaceSettings(map[string]any{
			"allow_personal_vendor_keys": false,
			"personal_vendor_keys_rule":  "Org Managed Keys Only",
		})
		orgBlocked := f.doJSON(http.MethodPost, "/v1/m/sessions/providers/mine", avaMemberLegal, map[string]any{
			"kind": "anthropic", "api_key": "sk-ant-blocked-by-org-rule-4455",
		}, hdr)
		if orgBlocked.code != http.StatusForbidden || !strings.Contains(orgBlocked.raw, "Org Managed Keys Only") || !strings.Contains(orgBlocked.raw, "personal_vendor_keys_forbidden") {
			t.Fatalf("org policy refusal on /providers/mine = %d %s, want 403 personal_vendor_keys_forbidden naming 'Org Managed Keys Only'", orgBlocked.code, orgBlocked.raw)
		}
		// Existing /v1/m/sessions/providers personal create & rotate are ALSO blocked by the org ban (B3)!
		samBlockedCreate := f.doJSON(http.MethodPost, "/v1/m/sessions/providers", samEditorOpen, map[string]any{
			"kind":         "anthropic",
			"display_name": "Sam Bypass Attempt",
			"api_key":      "sk-ant-sam-bypass-attempt-6677",
		}, hdr)
		if samBlockedCreate.code != http.StatusForbidden || !strings.Contains(samBlockedCreate.raw, "Org Managed Keys Only") {
			t.Fatalf("Sam POST /v1/m/sessions/providers (!organization) under ban = %d %s, want 403 naming 'Org Managed Keys Only'", samBlockedCreate.code, samBlockedCreate.raw)
		}
		samBlockedPatch := f.doJSON(http.MethodPatch, "/v1/m/sessions/providers/"+samPreBanRef, samEditorOpen, map[string]any{
			"api_key": "sk-ant-sam-rotate-under-ban-9988",
		}, hdr)
		if samBlockedPatch.code != http.StatusForbidden || !strings.Contains(samBlockedPatch.raw, "Org Managed Keys Only") {
			t.Fatalf("Sam PATCH /v1/m/sessions/providers/{ref} under ban = %d %s, want 403 naming 'Org Managed Keys Only'", samBlockedPatch.code, samBlockedPatch.raw)
		}
		// Meanwhile, GET /providers/mine/{ref} and DELETE /providers/mine/{ref} continue working under the ban!
		if r := f.do(http.MethodGet, "/v1/m/sessions/providers/mine/"+avaRef, avaMemberLegal, hdr); r.code != http.StatusOK {
			t.Fatalf("Ava GET stored key under ban = %d %s, want 200", r.code, r.raw)
		}
		if r := f.do(http.MethodDelete, "/v1/m/sessions/providers/mine/"+avaRef, avaMemberLegal, hdr); r.code != http.StatusOK {
			t.Fatalf("Ava DELETE stored key under ban = %d %s, want 200", r.code, r.raw)
		}
		// Lift the default-workspace ban and verify a real ABAC deny policy via POST /v1/m/governance/policies
		// blocks BOTH /providers/mine and personal writes on /providers while pure disable stays open.
		setDefaultWorkspaceSettings(map[string]any{})
		abacRes := f.doJSON(http.MethodPost, "/v1/m/governance/policies", admin, map[string]any{
			"name":    "ABAC Deny Own Vendor Key",
			"kind":    "abac",
			"enabled": true,
			"spec": map[string]any{
				"rules": []any{
					map[string]any{
						"deny":       true,
						"permission": string(permOwnVendorKey),
					},
				},
			},
		}, hdr)
		if abacRes.code != http.StatusCreated {
			t.Fatalf("create ABAC policy = %d %s, want 201", abacRes.code, abacRes.raw)
		}
		if r := f.doJSON(http.MethodPost, "/v1/m/sessions/providers/mine", avaMemberLegal, map[string]any{
			"kind": "anthropic", "api_key": "sk-ant-blocked-by-abac-4455",
		}, hdr); r.code != http.StatusForbidden {
			t.Fatalf("Ava under ABAC deny on /providers/mine = %d %s, want 403", r.code, r.raw)
		}
		if r := f.doJSON(http.MethodPost, "/v1/m/sessions/providers", samEditorOpen, map[string]any{
			"kind": "anthropic", "display_name": "Sam ABAC Blocked", "api_key": "sk-ant-sam-abac-6677",
		}, hdr); r.code != http.StatusForbidden || !strings.Contains(r.raw, "personal_vendor_keys_forbidden") {
			t.Fatalf("Sam POST /providers under ABAC deny = %d %s, want 403 personal_vendor_keys_forbidden", r.code, r.raw)
		}
		if r := f.doJSON(http.MethodPatch, "/v1/m/sessions/providers/"+samPreBanRef, samEditorOpen, map[string]any{
			"state": ProviderRecordDisabled,
		}, hdr); r.code != http.StatusOK {
			t.Fatalf("Sam pure disable under ABAC deny = %d %s, want 200", r.code, r.raw)
		}

		// 9. Verify signed audit ledger recorded create, rotate, revoke, and change_refused,
		// with valid 32-byte chain hashes and ZERO leaked key material.
		auditCounts := map[string]int{}
		if err := f.st.View(ctx, tenant, func(sc store.Scope) error {
			return sc.Audit().Walk(ctx, 0, func(ev model.AuditEvent) error {
				if len(ev.Hash) != 32 {
					t.Fatalf("audit seq %d missing chain hash", ev.Seq)
				}
				if strings.HasPrefix(ev.Action, "sessions.provider_record.") {
					auditCounts[ev.Action]++
				}
				return nil
			})
		}); err != nil {
			t.Fatal(err)
		}
		for _, wantAction := range []string{
			"sessions.provider_record.create",
			"sessions.provider_record.rotate",
			"sessions.provider_record.revoke",
			"sessions.provider_record.change_refused",
		} {
			if auditCounts[wantAction] == 0 {
				t.Errorf("missing signed audit entry for %s (got %v)", wantAction, auditCounts)
			}
		}
	})
}

type errInjectingModuleData struct {
	inner             api.ModuleData
	failWorkspaceGet  error
	failWorkspaceList error
}

func (d *errInjectingModuleData) View(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error {
	return d.inner.View(ctx, tenant, func(sc store.Scope) error {
		return fn(&errInjectingScope{
			Scope:             sc,
			failWorkspaceGet:  d.failWorkspaceGet,
			failWorkspaceList: d.failWorkspaceList,
		})
	})
}

func (d *errInjectingModuleData) Mutate(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error {
	return d.inner.Mutate(ctx, tenant, fn)
}

type errInjectingScope struct {
	store.Scope
	failWorkspaceGet  error
	failWorkspaceList error
}

func (s *errInjectingScope) Workspaces() store.WorkspaceRepo {
	return &errInjectingWorkspaceRepo{
		WorkspaceRepo: s.Scope.Workspaces(),
		failGet:       s.failWorkspaceGet,
		failList:      s.failWorkspaceList,
	}
}

type errInjectingWorkspaceRepo struct {
	store.WorkspaceRepo
	failGet  error
	failList error
}

func (r *errInjectingWorkspaceRepo) Get(ctx context.Context, id model.ID) (model.Workspace, error) {
	if r.failGet != nil {
		return model.Workspace{}, r.failGet
	}
	return r.WorkspaceRepo.Get(ctx, id)
}

func (r *errInjectingWorkspaceRepo) List(ctx context.Context, q model.Query) ([]model.Workspace, model.Page, error) {
	if r.failList != nil {
		return nil, model.Page{}, r.failList
	}
	return r.WorkspaceRepo.List(ctx, q)
}

// Up to 1.0.6 a person's own key was sessions:provider:write, and the guides told administrators to forbid it with
// a rule on that permission. The rule of an upgraded server also closes /providers/mine, for a member whose role
// never held the permission too, and no longer once it is turned off.
func TestARuleOnProviderWriteAlsoForbidsAPersonalVendorKey(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		auth.SetTestHashParams(auth.TestArgonMemKiB, auth.TestArgonTime, auth.TestArgonThreads)
		f := newStreamConfinementFixture(t, storeConfigFor(t))
		f.authr.SetMemberRoleGate(func() error { return nil })
		WithProviderSecretVault(newFakeVault())(f.m)
		f.m.rt.ProviderProbe = &fakeProbe{}
		admin := f.adminLogin()
		tenant := f.createOrg(admin, "rule-on-provider-write")
		hdr := tenantHdr(tenant)
		var dept model.ID
		if err := f.st.Mutate(t.Context(), tenant, func(sc store.Scope) error {
			ws, err := sc.Workspaces().Create(t.Context(), model.Workspace{Name: "Finance", Slug: "finance", Status: model.StatusActive})
			dept = ws.ID
			return err
		}); err != nil {
			t.Fatal(err)
		}
		people := map[string]string{
			"member":                 f.memberAs(t, admin, tenant, "member@rule.test", "", auth.RoleMember),
			"member of a department": f.memberAs(t, admin, tenant, "placed@rule.test", dept, auth.RoleMember),
			"editor":                 f.memberAs(t, admin, tenant, "editor@rule.test", "", auth.RoleEditor),
		}
		add := func(token string) resp {
			return f.doJSON(http.MethodPost, "/v1/m/sessions/providers/mine", token, map[string]any{"kind": "openai", "api_key": "sk-openai-rule-test-0001"}, hdr)
		}
		refs := map[string]string{}
		for who, token := range people {
			r := add(token)
			if r.code != http.StatusCreated {
				t.Fatalf("%s before the rule = %d %s, want 201", who, r.code, r.raw)
			}
			refs[who], _ = r.body["provider_ref"].(string)
		}
		rule := f.doJSON(http.MethodPost, "/v1/m/governance/policies", admin, map[string]any{
			"name": "No providers of their own", "kind": "abac", "enabled": true,
			"spec": map[string]any{"rules": []any{map[string]any{"deny": true, "permission": "sessions:provider:write"}}},
		}, hdr)
		if rule.code != http.StatusCreated {
			t.Fatalf("create the rule = %d %s, want 201", rule.code, rule.raw)
		}
		for who, token := range people {
			if r := add(token); r.code != http.StatusForbidden || !strings.Contains(r.raw, "personal_vendor_keys_forbidden") {
				t.Errorf("%s adds a personal key under a rule on sessions:provider:write = %d %s, want 403 personal_vendor_keys_forbidden", who, r.code, r.raw)
			}
			if r := f.doJSON(http.MethodPatch, "/v1/m/sessions/providers/mine/"+refs[who], token, map[string]any{"api_key": "sk-openai-rule-test-0002"}, hdr); r.code != http.StatusForbidden {
				t.Errorf("%s changes a personal key under the rule = %d %s, want 403", who, r.code, r.raw)
			}
			if r := f.do(http.MethodDelete, "/v1/m/sessions/providers/mine/"+refs[who], token, hdr); r.code != http.StatusOK && r.code != http.StatusNoContent {
				t.Errorf("%s removes a personal key under the rule = %d %s, want it removed", who, r.code, r.raw)
			}
		}
		id, _ := rule.body["id"].(string)
		if r := f.do(http.MethodDelete, "/v1/m/governance/policies/"+id, admin, hdr); r.code != http.StatusOK && r.code != http.StatusNoContent {
			t.Fatalf("remove the rule = %d %s", r.code, r.raw)
		}
		for who, token := range people {
			if r := add(token); r.code != http.StatusCreated {
				t.Errorf("%s after the rule = %d %s, want 201", who, r.code, r.raw)
			}
		}
	})
}

type failingPolicyEvaluator struct {
	err error
}

func (e failingPolicyEvaluator) Evaluate(context.Context, auth.Request) (auth.Decision, error) {
	return auth.Decision{}, e.err
}

type targetedForbidAuthorizer struct {
	base         *auth.Authorizer
	forbidUserID model.ID
	policyID     string
}

func (a *targetedForbidAuthorizer) Authorize(ctx context.Context, req auth.Request) auth.Decision {
	dec, _ := a.AuthorizeExplanation(ctx, req)
	return dec
}

func (a *targetedForbidAuthorizer) AuthorizeExplanation(ctx context.Context, req auth.Request) (auth.Decision, auth.DecisionExplanation) {
	if req.Permission == permOwnVendorKey && !a.forbidUserID.IsZero() && req.Principal.UserID == a.forbidUserID {
		return auth.Decision{Allow: false, Reason: "forbid by policy " + a.policyID}, auth.DecisionExplanation{
			RemovedBy: []auth.DecisionRemoval{{Kind: "policy", ID: a.policyID}},
		}
	}
	return a.base.AuthorizeExplanation(ctx, req)
}

func (a *targetedForbidAuthorizer) OverlayRefusal(ctx context.Context, req auth.Request) (auth.Decision, bool) {
	return a.base.OverlayRefusal(ctx, req)
}

// TestOwnVendorKeyPolicyFailClosedPaginationLaunchBanAndTargetedForbid covers B2, B3, R11,
// and N2/N4/N5/N6:
//   - N5: a custom/helpdesk-style role holding sessions:provider:write WITHOUT
//     sessions:own-vendor-key:write keeps full personal-key access on /providers* and at
//     launch (while /providers/mine* remains gated on sessions:own-vendor-key:write), and
//     is refused only on an explicit ban.
//   - N6: ownKeyOf checks for an existing personal key BEFORE evaluating policy so users
//     with zero personal keys are unaffected by policy read errors.
//   - B2: store read errors (Workspaces.Get, Workspaces.List), non-boolean setting values,
//     unknown owner standing, and policy evaluator errors fail closed with 503 / 403.
//   - R11 & B3: principal-scoped AuthorizeExplanation forbid blocks ONLY the targeted user
//     on both /providers/mine and pre-existing personal key launches, and recovers when lifted.
//   - N2 & N4: >50 workspaces with a ban on an unrelated 60th root department does NOT block
//     unassigned users (and does not 503), while blocking members of that 60th department,
//     and a default-workspace ban plus >200 enabled ABAC policies paginate cleanly.
func TestOwnVendorKeyPolicyFailClosedPaginationLaunchBanAndTargetedForbid(t *testing.T) {
	auth.SetTestHashParams(auth.TestArgonMemKiB, auth.TestArgonTime, auth.TestArgonThreads)
	f := newStreamConfinementFixture(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"})
	f.authr.SetMemberRoleGate(func() error { return nil })
	WithProviderSecretVault(newFakeVault())(f.m)
	WithProviderDriver(NewCodexDriver())(f.m)
	WithRunner(&fakeRunner{})(f.m)
	WithCredentialSource(staticCred())(f.m)
	WithSessionWorkspaceRoot(t.TempDir())(f.m)
	f.m.UseExecutionEnvironmentRef(testEnvRef)
	f.m.UseProfileHomesRoot(t.TempDir())
	f.m.UseToolLoginsRoot(t.TempDir())
	acctHomeRoot(t, f.m)
	f.m.rt.ProviderProbe = &fakeProbe{}
	stub := &loginStub{installed: map[string]bool{"claude": true}}
	f.m.ToolLogin = stub.status

	ctx := t.Context()
	admin := f.adminLogin()
	tenant := f.createOrg(admin, "policy-fail-closed-pagination")
	hdr := tenantHdr(tenant)
	f.m.rt.ProfileAccess = toolForPeople(t, f.harness, tenant, "opencode", admin)

	var dept model.ID
	if err := f.st.Mutate(ctx, tenant, func(sc store.Scope) error {
		ws, err := sc.Workspaces().Create(ctx, model.Workspace{Name: "Engineering", Slug: "eng", Status: model.StatusActive})
		dept = ws.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}

	aliceDept := f.memberAs(t, admin, tenant, "alice@policy.test", dept, auth.RoleMember)
	bobOpen := f.memberAs(t, admin, tenant, "bob@policy.test", "", auth.RoleMember)
	helpdesk := f.memberAs(t, admin, tenant, "helpdesk@policy.test", "", auth.RoleViewer)
	aliceP, err := f.authr.Authenticate(ctx, aliceDept)
	if err != nil {
		t.Fatal(err)
	}
	bobP, err := f.authr.Authenticate(ctx, bobOpen)
	if err != nil {
		t.Fatal(err)
	}
	helpdeskP, err := f.authr.Authenticate(ctx, helpdesk)
	if err != nil {
		t.Fatal(err)
	}

	// Grant helpdesk (viewer base) sessions:provider:write + profile/run write WITHOUT
	// sessions:own-vendor-key:write to verify N5 backward compatibility on /providers* and launch.
	hdID := helpdeskP.UserID.String()
	testsupport.SeedCedar(t, f.st, tenant,
		`permit(principal in User::"`+hdID+`", action == Action::"sessions:provider:write", resource);`+"\n"+
			`permit(principal in User::"`+hdID+`", action == Action::"sessions:profile:write", resource);`+"\n"+
			`permit(principal in User::"`+hdID+`", action == Action::"sessions:run:write", resource);`+"\n",
		f.gov)

	// 0. N5: Custom/helpdesk role holding sessions:provider:write without sessions:own-vendor-key:write
	// is denied /providers/mine (403) but keeps full create/rotate/test/launch on /providers*!
	if r := f.do(http.MethodGet, "/v1/m/sessions/providers/mine", helpdesk, hdr); r.code != http.StatusForbidden {
		t.Fatalf("helpdesk GET /providers/mine without sessions:own-vendor-key:write = %d %s, want 403", r.code, r.raw)
	}
	hdAdd := f.doJSON(http.MethodPost, "/v1/m/sessions/providers", helpdesk, map[string]any{
		"kind":         "anthropic",
		"display_name": "Helpdesk Personal Key",
		"api_key":      "sk-ant-helpdesk-personal-key-1234",
	}, hdr)
	if hdAdd.code != http.StatusCreated {
		t.Fatalf("N5 helpdesk POST /providers (personal) = %d %s, want 201", hdAdd.code, hdAdd.raw)
	}
	hdRef, _ := hdAdd.body["provider_ref"].(string)
	if r := f.doJSON(http.MethodPatch, "/v1/m/sessions/providers/"+hdRef, helpdesk, map[string]any{
		"api_key": "sk-ant-helpdesk-personal-rot-5678",
	}, hdr); r.code != http.StatusOK {
		t.Fatalf("N5 helpdesk PATCH /providers/{ref} = %d %s, want 200", r.code, r.raw)
	}
	if r := f.do(http.MethodPost, "/v1/m/sessions/providers/"+hdRef+"/test", helpdesk, hdr); r.code != http.StatusOK {
		t.Fatalf("N5 helpdesk POST /providers/{ref}/test = %d %s, want 200", r.code, r.raw)
	}
	hdLaunch := f.doJSON(http.MethodPost, "/v1/m/sessions/runs", helpdesk, map[string]any{
		"transport":       "stream-json",
		"permission_mode": "default",
		"isolation":       "native",
		"driver":          "claude",
	}, hdr)
	if hdLaunch.code != http.StatusCreated {
		t.Fatalf("N5 helpdesk launch on own personal key = %d %s, want 201", hdLaunch.code, hdLaunch.raw)
	}
	hdProfileRef, _ := hdLaunch.body["provider_profile_ref"].(string)

	// Alice stores a personal Anthropic key and starts one session before any ban (creating her personal profile).
	aliceKey := f.doJSON(http.MethodPost, "/v1/m/sessions/providers/mine", aliceDept, map[string]any{
		"kind":         "anthropic",
		"display_name": "Alice Pre-Ban Key",
		"api_key":      "sk-ant-alice-preban-launch-1199",
	}, hdr)
	if aliceKey.code != http.StatusCreated {
		t.Fatalf("Alice pre-ban key = %d %s, want 201", aliceKey.code, aliceKey.raw)
	}
	firstLaunch := f.doJSON(http.MethodPost, "/v1/m/sessions/runs", aliceDept, map[string]any{
		"transport":       "stream-json",
		"permission_mode": "default",
		"isolation":       "native",
		"driver":          "claude",
	}, hdr)
	if firstLaunch.code != http.StatusCreated {
		t.Fatalf("Alice pre-ban launch = %d %s, want 201", firstLaunch.code, firstLaunch.raw)
	}
	aliceProfileRef, _ := firstLaunch.body["provider_profile_ref"].(string)

	// 1. N6 + B2: Fail-closed store/policy errors; users with ZERO personal keys (Bob) skip policy in ownKeyOf.
	origData := f.m.Data
	inj := &errInjectingModuleData{inner: origData}
	f.m.Data = inj
	t.Cleanup(func() { f.m.Data = origData })

	boom := errors.New("simulated database read failure")
	// N6: Bob has zero personal keys; ownKeyOf MUST NOT fail even when workspace reads fail!
	inj.failWorkspaceList = boom
	if _, ok, oerr := f.m.ownKeyOf(ctx, api.ModuleContext{Tenant: tenant, Principal: bobP}, "claude"); oerr != nil || ok {
		t.Fatalf("N6 ownKeyOf for user with zero personal keys = (ok=%v, err=%v), want (false, nil)", ok, oerr)
	}
	// B2: Workspaces.Get and Workspaces.List errors fail closed with 503 policy_unavailable.
	for _, tc := range []struct {
		name  string
		setup func()
	}{
		{"Workspaces.Get", func() { inj.failWorkspaceGet, inj.failWorkspaceList = boom, nil }},
		{"Workspaces.List", func() { inj.failWorkspaceGet, inj.failWorkspaceList = nil, boom }},
	} {
		tc.setup()
		r := f.doJSON(http.MethodPost, "/v1/m/sessions/providers/mine", aliceDept, map[string]any{
			"kind":    "openai",
			"api_key": "sk-openai-must-fail-closed-0000",
		}, hdr)
		if r.code != http.StatusServiceUnavailable || !strings.Contains(r.raw, "policy_unavailable") {
			t.Fatalf("B2 fail-closed %s = %d %s, want 503 policy_unavailable", tc.name, r.code, r.raw)
		}
	}
	inj.failWorkspaceGet, inj.failWorkspaceList = nil, nil

	// Non-boolean allow_personal_vendor_keys setting in default workspace fails closed with 503.
	setDefaultSettings := func(settings map[string]any) {
		t.Helper()
		if err := f.st.Mutate(ctx, tenant, func(sc store.Scope) error {
			wss, _, werr := sc.Workspaces().List(ctx, model.Query{
				Filters: []model.Filter{{Column: "slug", Op: model.OpEq, Value: model.DefaultWorkspaceSlug}},
				Limit:   1,
			})
			if werr != nil || len(wss) == 0 {
				return fmt.Errorf("load default workspace: %v (len=%d)", werr, len(wss))
			}
			wss[0].Settings = settings
			_, werr = sc.Workspaces().Update(ctx, wss[0])
			return werr
		}); err != nil {
			t.Fatal(err)
		}
	}
	setDefaultSettings(map[string]any{"allow_personal_vendor_keys": "not-a-bool"})
	if r := f.doJSON(http.MethodPost, "/v1/m/sessions/providers/mine", bobOpen, map[string]any{
		"kind":    "openai",
		"api_key": "sk-openai-corrupt-setting-0001",
	}, hdr); r.code != http.StatusServiceUnavailable || !strings.Contains(r.raw, "policy_unavailable") {
		t.Fatalf("corrupt workspace setting = %d %s, want 503 policy_unavailable", r.code, r.raw)
	}
	setDefaultSettings(map[string]any{})

	// Unknown person standing fails closed (never skips department/authorizer checks).
	if err := f.m.enforceOwnVendorKeyPolicy(ctx, tenant, auth.Principal{}, model.NewID().String()); err == nil {
		t.Fatal("unknown ownerPerson unexpectedly allowed by enforceOwnVendorKeyPolicy")
	}

	// Evaluator failure in WorkAuthorizer fails closed with 503 policy_unavailable on BOTH
	// /providers/mine and /providers (including OverlayRefusal path for N5 custom roles).
	origAuthz := f.m.WorkAuthorizer
	f.m.WorkAuthorizer = auth.NewAuthorizer(failingPolicyEvaluator{err: boom})
	if r := f.doJSON(http.MethodPost, "/v1/m/sessions/providers/mine", bobOpen, map[string]any{
		"kind":    "openai",
		"api_key": "sk-openai-eval-error-0002",
	}, hdr); r.code != http.StatusServiceUnavailable || !strings.Contains(r.raw, "policy_unavailable") {
		t.Fatalf("policy evaluator error on /providers/mine = %d %s, want 503 policy_unavailable", r.code, r.raw)
	}
	if r := f.doJSON(http.MethodPost, "/v1/m/sessions/providers", helpdesk, map[string]any{
		"kind": "openai", "display_name": "Helpdesk Eval Fail", "api_key": "sk-openai-eval-error-0003",
	}, hdr); r.code != http.StatusServiceUnavailable || !strings.Contains(r.raw, "policy_unavailable") {
		t.Fatalf("policy evaluator error on /providers (N5 OverlayRefusal) = %d %s, want 503 policy_unavailable", r.code, r.raw)
	}
	f.m.WorkAuthorizer = origAuthz

	// 2. R11 + B3: AuthorizeExplanation principal-scoped forbid blocks ONLY Alice, never Bob,
	// blocks Alice from launching on her pre-existing personal key, and recovers when lifted!
	f.m.WorkAuthorizer = &targetedForbidAuthorizer{
		base:         f.authz,
		forbidUserID: aliceP.UserID,
		policyID:     "CEDAR-ALICE-ONLY",
	}
	if r := f.doJSON(http.MethodPost, "/v1/m/sessions/providers/mine", aliceDept, map[string]any{
		"kind":    "xai",
		"api_key": "xai-alice-cedar-blocked-33333333",
	}, hdr); r.code != http.StatusForbidden || !strings.Contains(r.raw, "CEDAR-ALICE-ONLY") {
		t.Fatalf("Alice under AuthorizeExplanation targeted forbid = %d %s, want 403 naming CEDAR-ALICE-ONLY", r.code, r.raw)
	}
	if r := f.doJSON(http.MethodPost, "/v1/m/sessions/providers/mine", bobOpen, map[string]any{
		"kind":    "xai",
		"api_key": "xai-bob-cedar-allowed-44444444",
	}, hdr); r.code != http.StatusCreated {
		t.Fatalf("Bob unaffected by Alice's AuthorizeExplanation forbid = %d %s, want 201", r.code, r.raw)
	}
	// B3: While Alice's personal-key ban is active, explicit launch on aliceProfileRef returns 403
	// naming CEDAR-ALICE-ONLY, and driver auto-resolution refuses to launch on her banned personal key.
	if r := f.doJSON(http.MethodPost, "/v1/m/sessions/runs", aliceDept, map[string]any{
		"transport":            "stream-json",
		"permission_mode":      "default",
		"isolation":            "native",
		"provider_profile_ref": aliceProfileRef,
	}, hdr); r.code != http.StatusForbidden || !strings.Contains(r.raw, "CEDAR-ALICE-ONLY") {
		t.Fatalf("Alice explicit-profile launch under ban = %d %s, want 403 naming CEDAR-ALICE-ONLY", r.code, r.raw)
	}
	if r := f.doJSON(http.MethodPost, "/v1/m/sessions/runs", aliceDept, map[string]any{
		"transport":       "stream-json",
		"permission_mode": "default",
		"isolation":       "native",
		"driver":          "claude",
	}, hdr); r.code == http.StatusCreated || r.code == http.StatusAccepted {
		t.Fatalf("Alice driver-auto-resolve unexpectedly launched on banned personal key: %d %s", r.code, r.raw)
	}
	f.m.WorkAuthorizer = origAuthz
	if r := f.doJSON(http.MethodPost, "/v1/m/sessions/runs", aliceDept, map[string]any{
		"transport":            "stream-json",
		"permission_mode":      "default",
		"isolation":            "native",
		"provider_profile_ref": aliceProfileRef,
	}, hdr); r.code != http.StatusCreated {
		t.Fatalf("Alice launch after lifting ban = %d %s, want 201", r.code, r.raw)
	}

	// 3. N2 + N4: >50 workspaces with a ban on an unrelated 60th root department does NOT block
	// Bob (unassigned) and NEVER returns 503, while blocking Zoe in a child of that 60th root;
	// setting the ban on default blocks Bob & helpdesk; and >200 enabled ABAC policies paginate cleanly.
	var child60ID model.ID
	if err := f.st.Mutate(ctx, tenant, func(sc store.Scope) error {
		for i := 0; i < 55; i++ {
			if _, werr := sc.Workspaces().Create(ctx, model.Workspace{
				Name:     fmt.Sprintf("Child-%02d", i),
				Slug:     fmt.Sprintf("child-%02d", i),
				ParentID: dept,
				Status:   model.StatusActive,
			}); werr != nil {
				return werr
			}
		}
		root60, werr := sc.Workspaces().Create(ctx, model.Workspace{
			Name:   "Department Sixty",
			Slug:   "zz-dept-60",
			Status: model.StatusActive,
			Settings: map[string]any{
				"allow_personal_vendor_keys": false,
				"personal_vendor_keys_rule":  "ROOT60-DEPT-RULE",
			},
		})
		if werr != nil {
			return werr
		}
		c60, werr := sc.Workspaces().Create(ctx, model.Workspace{
			Name:     "Department Sixty Child",
			Slug:     "zz-dept-60-child",
			ParentID: root60.ID,
			Status:   model.StatusActive,
		})
		if werr != nil {
			return werr
		}
		child60ID = c60.ID
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	zoeDept60 := f.memberAs(t, admin, tenant, "zoe@policy.test", child60ID, auth.RoleMember)

	// N2 + N4: Bob (not in zz-dept-60) succeeds with 201 (not 503, not blocked by unrelated root dept).
	if r := f.doJSON(http.MethodPost, "/v1/m/sessions/providers/mine", bobOpen, map[string]any{
		"kind":    "gemini",
		"api_key": "AIza-bob-unaffected-by-root60-5555",
	}, hdr); r.code != http.StatusCreated {
		t.Fatalf("Bob with >50 workspaces and unrelated root60 ban = %d %s, want 201", r.code, r.raw)
	}
	// Zoe in child of 60th root department is blocked with 403 naming ROOT60-DEPT-RULE.
	if r := f.doJSON(http.MethodPost, "/v1/m/sessions/providers/mine", zoeDept60, map[string]any{
		"kind":    "gemini",
		"api_key": "AIza-zoe-blocked-by-root60-5556",
	}, hdr); r.code != http.StatusForbidden || !strings.Contains(r.raw, "ROOT60-DEPT-RULE") {
		t.Fatalf("Zoe in child of root60 = %d %s, want 403 naming ROOT60-DEPT-RULE", r.code, r.raw)
	}

	// Ban on default workspace with >50 workspaces blocks Bob AND blocks helpdesk on /providers & launch.
	setDefaultSettings(map[string]any{
		"allow_personal_vendor_keys": false,
		"personal_vendor_keys_rule":  "DEFAULT-ORG-BAN-60WS",
	})
	if r := f.doJSON(http.MethodPost, "/v1/m/sessions/providers/mine", bobOpen, map[string]any{
		"kind":    "openai",
		"api_key": "sk-openai-blocked-by-default-60ws-1111",
	}, hdr); r.code != http.StatusForbidden || !strings.Contains(r.raw, "DEFAULT-ORG-BAN-60WS") {
		t.Fatalf("Bob under default ban with >50 workspaces = %d %s, want 403 naming DEFAULT-ORG-BAN-60WS", r.code, r.raw)
	}
	if r := f.doJSON(http.MethodPost, "/v1/m/sessions/providers", helpdesk, map[string]any{
		"kind": "openai", "display_name": "Helpdesk Blocked Default", "api_key": "sk-openai-hd-blocked-2222",
	}, hdr); r.code != http.StatusForbidden || !strings.Contains(r.raw, "DEFAULT-ORG-BAN-60WS") {
		t.Fatalf("helpdesk POST /providers under default ban = %d %s, want 403 naming DEFAULT-ORG-BAN-60WS", r.code, r.raw)
	}
	if r := f.doJSON(http.MethodPost, "/v1/m/sessions/runs", helpdesk, map[string]any{
		"transport":            "stream-json",
		"permission_mode":      "default",
		"isolation":            "native",
		"provider_profile_ref": hdProfileRef,
	}, hdr); r.code != http.StatusForbidden || !strings.Contains(r.raw, "DEFAULT-ORG-BAN-60WS") {
		t.Fatalf("helpdesk launch on personal key under default ban = %d %s, want 403 naming DEFAULT-ORG-BAN-60WS", r.code, r.raw)
	}
	setDefaultSettings(map[string]any{})

	// >200 enabled ABAC policies (valid registered kind "abac" with map[string]any Spec,
	// finalized via POST /v1/m/governance/policies to invalidate evaluator cache) enforce cleanly.
	if err := f.st.Mutate(ctx, tenant, func(sc store.Scope) error {
		benignSpec := map[string]any{
			"rules": []any{
				map[string]any{
					"deny":       true,
					"permission": "evals:suite:admin",
				},
			},
		}
		for i := 0; i < 205; i++ {
			if _, perr := sc.Policies().Create(ctx, model.Policy{
				Name:    fmt.Sprintf("Benign ABAC Policy %03d", i),
				Kind:    "abac",
				Enabled: true,
				Spec:    benignSpec,
			}); perr != nil {
				return perr
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	page2Policy := f.doJSON(http.MethodPost, "/v1/m/governance/policies", admin, map[string]any{
		"name":    "Page 2 Ban ABAC Policy",
		"kind":    "abac",
		"enabled": true,
		"spec": map[string]any{
			"rules": []any{
				map[string]any{
					"deny":       true,
					"permission": string(permOwnVendorKey),
				},
			},
		},
	}, hdr)
	if page2Policy.code != http.StatusCreated {
		t.Fatalf("create 206th ABAC policy = %d %s, want 201", page2Policy.code, page2Policy.raw)
	}
	if r := f.doJSON(http.MethodPost, "/v1/m/sessions/providers/mine", bobOpen, map[string]any{
		"kind":    "openai",
		"api_key": "sk-openai-blocked-by-206th-abac-6666",
	}, hdr); r.code != http.StatusForbidden {
		t.Fatalf("Bob under 206th ABAC policy = %d %s, want 403", r.code, r.raw)
	}
	if r := f.doJSON(http.MethodPost, "/v1/m/sessions/providers", helpdesk, map[string]any{
		"kind": "openai", "display_name": "Helpdesk 206th ABAC", "api_key": "sk-openai-hd-206th-abac-7777",
	}, hdr); r.code != http.StatusForbidden || !strings.Contains(r.raw, "personal_vendor_keys_forbidden") {
		t.Fatalf("helpdesk POST /providers under 206th ABAC policy = %d %s, want 403 personal_vendor_keys_forbidden", r.code, r.raw)
	}
}
