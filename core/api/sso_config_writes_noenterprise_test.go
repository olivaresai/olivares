// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Configuring SSO is Business (TestSSOConfigLifecycle runs it in the licensed build). This
// engine is built without the Community composition, which refuses every SSO route
// (api.RefuseSingleSignOn; cmd/olivares TestCommunityAnswersEverySSORouteNamingBusiness): here
// the shared read and removal handlers serve a stored configuration as the licensed build does,
// never show its secret, and removing it turns SSO off even over a live fallback provider;
// saving and testing one answer the route gate's 403 edition_required naming Business.
func TestSSOConfigStoredReadsAndRemoval(t *testing.T) {
	var svc *auth.FederationService
	h := newHarnessOpts(t, func(o *api.Options) {
		svc = auth.NewFederationService(o.Store, fakeSealer{}, fakeBuilder, &fakeFed{proto: auth.ProtocolOIDC}, nil)
		o.FederationService = svc
	})
	admin := h.adminLogin()
	h.elevate(admin)
	// The configuration is stored as the licensed build's PUT would store it.
	fixture := auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID(), Superadmin: true, DisplayName: "fixture"}
	if _, err := svc.PutConfig(context.Background(), fixture, auth.GlobalFederationScope, auth.FederationConfigInput{
		Protocol: auth.ProtocolOIDC, Enabled: true,
		OIDCIssuer: "https://idp.example", OIDCClientID: "cid", OIDCClientSecret: "shhh-secret",
	}); err != nil {
		t.Fatalf("store the SSO config: %v", err)
	}

	r := h.do("GET", "/v1/console/sso", admin, nil, nil)
	if r.code != http.StatusOK || r.body["configured"] != true || r.body["protocol"] != auth.ProtocolOIDC {
		t.Fatalf("get stored sso = %d %s", r.code, r.raw)
	}
	if _, leaked := r.body["oidc_client_secret"]; leaked {
		t.Fatalf("GET leaked the client secret: %v", r.body)
	}

	cfg := map[string]any{"protocol": "oidc", "enabled": true, "oidc_issuer": "https://idp.example", "oidc_client_id": "cid2", "oidc_client_secret": ""}
	for _, write := range []struct{ method, path string }{
		{"PUT", "/v1/console/sso"},
		{"POST", "/v1/console/sso/test"},
		{"PUT", "/v1/console/sso/idps/second"},
	} {
		w := h.do(write.method, write.path, admin, cfg, nil)
		body, _ := w.body["error"].(map[string]any)
		if w.code != http.StatusForbidden || body["code"] != "edition_required" || body["edition"] != license.EditionBusiness || body["capability"] != "sso" {
			t.Fatalf("%s %s = %d %s, want 403 edition_required naming business and sso", write.method, write.path, w.code, w.raw)
		}
	}
	if r := h.do("GET", "/v1/console/sso", admin, nil, nil); r.body["oidc_client_id"] != "cid" {
		t.Fatalf("a refused save changed the stored config: %s", r.raw)
	}

	if r := h.do("DELETE", "/v1/console/sso", admin, nil, nil); r.code != http.StatusNoContent {
		t.Fatalf("delete sso = %d %s", r.code, r.raw)
	}
	if r := h.do("GET", "/v1/auth/federation/start", "", nil, nil); r.code != http.StatusNotImplemented {
		t.Fatalf("federation start after delete = %d, want 501 even with a live fallback provider", r.code)
	}
}

// The list of identity providers and the reads and removals by alias and by tenant are
// what every edition keeps of the SSO admin surface (TestSSOConfigPerAliasIdPs runs the
// saves in the licensed build). Stored configurations are listed with the primary first
// and never a secret, each is read by its alias, a malformed alias is refused before the
// store, and removing an added one drops it from the list.
func TestSSOConfigStoredListAndAliasReads(t *testing.T) {
	ctx := context.Background()
	var svc *auth.FederationService
	h := newHarnessOpts(t, func(o *api.Options) {
		svc = auth.NewFederationService(o.Store, fakeSealer{}, fakeBuilder, auth.NoFederation{}, nil)
		o.FederationService = svc
	})
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	h.elevate(admin)

	r := h.do("GET", "/v1/console/sso/idps", admin, nil, nil)
	if r.code != http.StatusOK {
		t.Fatalf("list idps = %d %s", r.code, r.raw)
	}
	if idps, _ := r.body["idps"].([]any); len(idps) != 0 {
		t.Fatalf("initial idps = %v, want empty", r.body["idps"])
	}

	// Stored as the licensed build's PUT would store them: an active primary, an added
	// one staged inactive, and one of a tenant staged inactive.
	fixture := auth.Principal{Kind: auth.KindUser, Superadmin: true, UserID: model.NewID(), CredID: model.NewID()}
	for _, row := range []struct {
		scope         model.TenantID
		alias, issuer string
		enabled       bool
	}{
		{auth.GlobalFederationScope, model.DefaultFederationAlias, "https://default.idp", true},
		{auth.GlobalFederationScope, "backup", "https://backup.idp", false},
		{tenant, "azure", "https://acme.idp", false},
	} {
		if _, err := svc.PutConfigIdP(ctx, fixture, row.scope, row.alias, auth.FederationConfigInput{
			Protocol: auth.ProtocolOIDC, Enabled: row.enabled,
			OIDCIssuer: row.issuer, OIDCClientID: "cid", OIDCClientSecret: "s",
		}); err != nil {
			t.Fatalf("store the SSO config %q: %v", row.alias, err)
		}
	}

	r = h.do("GET", "/v1/console/sso/idps", admin, nil, nil)
	idps, _ := r.body["idps"].([]any)
	if len(idps) != 2 {
		t.Fatalf("idps = %v, want 2", r.body["idps"])
	}
	if idps[0].(map[string]any)["alias"] != "default" {
		t.Fatalf("first idp alias = %v, want default", idps[0].(map[string]any)["alias"])
	}
	for _, it := range idps {
		if _, leaked := it.(map[string]any)["oidc_client_secret"]; leaked {
			t.Fatalf("idp list leaked a secret: %v", it)
		}
	}

	if r := h.do("GET", "/v1/console/sso/idps/backup", admin, nil, nil); r.code != http.StatusOK ||
		r.body["configured"] != true || r.body["alias"] != "backup" || r.body["oidc_issuer"] != "https://backup.idp" {
		t.Fatalf("get idps/backup = %d %v", r.code, r.body)
	}
	if r := h.do("GET", "/v1/console/sso/tenants/"+tenant.String()+"/idps/azure", admin, nil, nil); r.code != http.StatusOK ||
		r.body["alias"] != "azure" || r.body["target_tenant"] != tenant.String() {
		t.Fatalf("get per-tenant idps/azure = %d %v", r.code, r.body)
	}
	for _, malformed := range []string{"Bad%20Alias", "%20"} {
		if r := h.do("GET", "/v1/console/sso/idps/"+malformed, admin, nil, nil); r.code != http.StatusBadRequest {
			t.Fatalf("malformed alias %q = %d, want 400", malformed, r.code)
		}
	}

	if r := h.do("DELETE", "/v1/console/sso/idps/backup", admin, nil, nil); r.code != http.StatusNoContent {
		t.Fatalf("delete idps/backup = %d %s", r.code, r.raw)
	}
	if r := h.do("GET", "/v1/console/sso/idps", admin, nil, nil); r.code != http.StatusOK {
		t.Fatalf("list after delete = %d", r.code)
	} else if idps, _ := r.body["idps"].([]any); len(idps) != 1 {
		t.Fatalf("after delete idps = %v, want 1 (default)", r.body["idps"])
	}
}

func TestCommunityRefusesTheSignInClaimsViews(t *testing.T) {
	h := newHarnessOpts(t, func(*api.Options) {})
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "claims")
	for _, path := range []string{"/v1/console/sso/claims", "/v1/members/sso-claims"} {
		r := h.do("GET", path, admin, nil, tenantHdr(tenant))
		body, _ := r.body["error"].(map[string]any)
		if r.code != http.StatusForbidden || body["code"] != "edition_required" || body["edition"] != license.EditionBusiness || body["capability"] != "sso" {
			t.Fatalf("GET %s = %d %s, want Business SSO refusal", path, r.code, r.raw)
		}
	}
}

// A managed provider left over from Business cannot create a claims record on either callback outcome.
func TestCommunitySignInRecordsNoClaims(t *testing.T) {
	ctx := context.Background()
	fed := &emailFallbackFed{fakeFed: fakeFed{proto: auth.ProtocolOIDC}, identity: auth.FederatedIdentity{
		Issuer: "https://issuer.example", Subject: "subject", Email: "bootstrap@corp.example",
		Groups: []string{"eng"}, GroupsRead: true}}
	var svc *auth.FederationService
	h := newHarnessOpts(t, func(o *api.Options) {
		svc = auth.NewFederationService(o.Store, fakeSealer{}, func(context.Context, auth.FederationParams) (auth.Federation, error) {
			return fed, nil
		}, auth.NoFederation{}, nil)
		o.FederationService = svc
	})
	root := h.adminLogin()
	p, err := h.authr.Authenticate(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PutConfig(ctx, p, auth.GlobalFederationScope, auth.FederationConfigInput{
		Protocol: auth.ProtocolOIDC, Enabled: true, OIDCIssuer: "https://issuer.example",
		OIDCClientID: "client", OIDCClientSecret: "secret",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.authr.CreateUser(ctx, p, auth.NewUser{Email: fed.identity.Email, Password: "fixture-local-password"}); err != nil {
		t.Fatal(err)
	}

	for _, verified := range []bool{false, true} {
		fed.identity.EmailVerified = verified
		r := completeFallbackCallback(t, h, auth.ProtocolOIDC)
		if (r.Code == http.StatusOK) != verified {
			t.Fatalf("verified %v: callback returned %d", verified, r.Code)
		}
		if err := h.st.AuthView(ctx, func(as store.AuthScope) error {
			rows, _, err := as.DeploymentSettings().List(ctx, model.Query{})
			if err != nil {
				return err
			}
			for _, row := range rows {
				var doc map[string]json.RawMessage
				if err := json.Unmarshal([]byte(row.Doc), &doc); err != nil {
					return err
				}
				if _, ok := doc["sso_claims"]; ok {
					t.Fatalf("verified %v: callback persisted sign-in claims", verified)
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
}

// The cleanup can expire Business data after a downgrade without a recorder or a claims view.
func TestCommunityExpiresClaimsLeftByBusiness(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 1, 2, 9, 0, 0, 0, time.UTC)
	var svc *auth.FederationService
	h := newHarnessOpts(t, func(o *api.Options) {
		svc = auth.NewFederationService(o.Store, fakeSealer{}, fakeBuilder, auth.NoFederation{}, nil).WithClock(func() time.Time { return now })
		o.FederationService = svc
	})
	root, err := h.authr.Authenticate(ctx, h.adminLogin())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PutConfig(ctx, root, auth.GlobalFederationScope, auth.FederationConfigInput{
		Protocol: auth.ProtocolOIDC, Enabled: true, OIDCIssuer: "https://issuer.example", OIDCClientID: "client", OIDCClientSecret: "secret",
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.st.AuthMutate(ctx, func(as store.AuthScope) error {
		configs, _, err := as.FederationConfigs().List(ctx, model.Query{})
		if err != nil {
			return err
		}
		if len(configs) != 1 {
			t.Fatalf("want one managed provider, got %d", len(configs))
		}
		raw, err := json.Marshal(map[string]any{"unrelated": true, "sso_claims": map[string]any{configs[0].ID.String(): map[string]any{"at": now.Add(-24*time.Hour + time.Minute), "future_field": "preserve"}}})
		if err != nil {
			return err
		}
		rows, _, err := as.DeploymentSettings().List(ctx, model.Query{})
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			_, err = as.DeploymentSettings().Create(ctx, model.DeploymentSettings{Doc: string(raw)})
		} else {
			rows[0].Doc = string(raw)
			_, err = as.DeploymentSettings().Update(ctx, rows[0])
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for i, want := range []int{0, 1} {
		if i > 0 {
			now = now.Add(5 * time.Minute)
		}
		n, err := svc.PruneSSOClaims(ctx)
		if err != nil || n != want {
			t.Fatalf("pass %d removed %d, want %d: %v", i, n, want, err)
		}
		if err := h.st.AuthView(ctx, func(as store.AuthScope) error {
			rows, _, err := as.DeploymentSettings().List(ctx, model.Query{})
			if err != nil {
				return err
			}
			if len(rows) != 1 {
				t.Fatalf("settings rows: %d", len(rows))
			}
			var doc map[string]json.RawMessage
			if err := json.Unmarshal([]byte(rows[0].Doc), &doc); err != nil {
				return err
			}
			if string(doc["unrelated"]) != "true" {
				t.Fatal("prune changed unrelated settings")
			}
			claims, ok := doc["sso_claims"]
			if ok != (i == 0) || ok && !strings.Contains(string(claims), `"future_field":"preserve"`) {
				t.Fatalf("wrong claims after pass %d", i)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
}
