// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The Community build does not carry single sign-on (EDITIONS I4, rule 5). Every SSO route
// answers 403 edition_required naming Olivares AI Business: reading and removing a stored
// configuration, saving and testing one, and the sign-in start, callback and SAML metadata.
// Never 501 sso_not_configured, which would tell a Community administrator to configure what
// this edition does not have. Whether nothing was stored or providers were stored under a
// license that carried single sign-on, no route reads, returns or removes them (they stay in
// the store and in a backup, read again with a license), and server-info offers no sign-in
// through them.

// ssoRefusedSecrets are the stored provider's sealed secrets: no answer may carry one.
var ssoRefusedSecrets = []string{"sealed-oidc-client-secret-fixture", "sealed-saml-sp-key-fixture", "sealed-saml-sign-key-fixture"}

func TestCommunityAnswersEverySSORouteNamingBusiness(t *testing.T) {
	for _, shape := range []string{"fresh", "stored before a downgrade"} {
		t.Run(shape, func(t *testing.T) {
			ctx := context.Background()
			h := newHarness(t)
			var stored []model.FederationConfig
			if shape != "fresh" {
				for _, row := range []struct {
					scope         model.TenantID
					alias, issuer string
				}{
					{auth.GlobalFederationScope, model.DefaultFederationAlias, "https://default.idp.example"},
					{auth.GlobalFederationScope, "backup", "https://backup.idp.example"},
					{model.TenantID(h.tenantA), model.DefaultFederationAlias, "https://acme.idp.example"},
					{model.TenantID(h.tenantA), "azure", "https://azure.idp.example"},
				} {
					if err := h.st.AuthMutate(ctx, func(as store.AuthScope) error {
						cfg, err := as.FederationConfigs().Create(ctx, model.FederationConfig{
							TargetTenantID: row.scope, Alias: row.alias, Protocol: auth.ProtocolOIDC,
							Status: model.StatusActive, OIDCIssuer: row.issuer, OIDCClientID: "downgrade-client",
							OIDCClientSecretSealed: ssoRefusedSecrets[0], SAMLSPKeySealed: ssoRefusedSecrets[1], SAMLSPSignKeySealed: ssoRefusedSecrets[2],
							ClaimedDomains: []string{"downgrade.example"},
						})
						stored = append(stored, cfg)
						return err
					}); err != nil {
						t.Fatalf("store the provider %s/%s: %v", row.scope, row.alias, err)
					}
				}
			}

			cfg := map[string]any{"protocol": "oidc", "enabled": true, "oidc_issuer": "https://new.idp.example", "oidc_client_id": "new", "oidc_client_secret": "new-secret"}
			ten := "/v1/console/sso/tenants/" + h.tenantA
			for _, route := range []struct {
				method, path string
				signedIn     bool
				body         any
			}{
				// The ten reads and removals of a stored configuration.
				{http.MethodGet, "/v1/console/sso", true, nil},
				{http.MethodGet, "/v1/console/sso/idps", true, nil},
				{http.MethodGet, "/v1/console/sso/idps/backup", true, nil},
				{http.MethodGet, ten, true, nil},
				{http.MethodGet, ten + "/idps", true, nil},
				{http.MethodGet, ten + "/idps/azure", true, nil},
				{http.MethodDelete, "/v1/console/sso/idps/backup", true, nil},
				{http.MethodDelete, ten + "/idps/azure", true, nil},
				{http.MethodDelete, ten, true, nil},
				{http.MethodDelete, "/v1/console/sso", true, nil},
				// Lifting require-SSO from a stored provider.
				{http.MethodDelete, "/v1/console/sso/require-sso", true, nil},
				// Saving and testing a configuration.
				{http.MethodPut, "/v1/console/sso", true, cfg},
				{http.MethodPut, "/v1/console/sso/idps/second", true, cfg},
				{http.MethodPut, ten, true, cfg},
				{http.MethodPut, ten + "/idps/second", true, cfg},
				{http.MethodPost, "/v1/console/sso/test", true, cfg},
				// The sign-in through a stored provider, for which nobody is signed in yet.
				{http.MethodGet, "/v1/auth/federation/start", false, nil},
				{http.MethodGet, "/v1/auth/federation/start?tenant=" + h.tenantA, false, nil},
				{http.MethodGet, "/v1/auth/federation/start?domain=downgrade.example", false, nil},
				{http.MethodGet, "/v1/auth/federation/callback?tenant=" + h.tenantA + "&state=forged&code=forged", false, nil},
				{http.MethodPost, "/v1/auth/federation/callback", false, nil},
				{http.MethodGet, "/v1/auth/federation/saml/metadata", false, nil},
				// The identity provider's sign-out, which nothing here can verify.
				{http.MethodPost, "/v1/auth/federation/oidc/backchannel-logout", false, nil},
				{http.MethodPost, "/v1/auth/federation/oidc/backchannel-logout?tenant=" + h.tenantA + "&idp=azure", false, nil},
			} {
				t.Run(route.method+" "+strings.ReplaceAll(route.path, h.tenantA, "{tenant}"), func(t *testing.T) {
					token, tenant := "", ""
					if route.signedIn {
						token, tenant = h.adminToken, h.tenantA
					}
					code, raw := h.req(route.method, route.path, token, tenant, route.body)
					var body struct {
						Error struct{ Code, Edition, Capability, Message string } `json:"error"`
					}
					_ = json.Unmarshal(raw, &body)
					if code != http.StatusForbidden || body.Error.Code != "edition_required" || body.Error.Edition != "business" ||
						body.Error.Capability != "sso" || !strings.Contains(body.Error.Message, "Olivares AI Business") {
						t.Errorf("= %d %s, want 403 edition_required naming Olivares AI Business", code, raw)
					}
					for _, what := range append([]string{"idp.example", "downgrade-client"}, ssoRefusedSecrets...) {
						if strings.Contains(string(raw), what) {
							t.Errorf("returned what was stored (%s): %s", what, raw)
						}
					}
				})
			}

			// Nothing stored was removed or changed: a later license reads it again.
			for _, want := range stored {
				if err := h.st.AuthView(ctx, func(as store.AuthScope) error {
					got, err := as.FederationConfigs().Get(ctx, want.ID)
					if err != nil {
						return err
					}
					if got.Version != want.Version || got.OIDCIssuer != want.OIDCIssuer || got.OIDCClientSecretSealed != want.OIDCClientSecretSealed {
						t.Errorf("the provider stored for %s/%s changed: %+v, want %+v", want.TargetTenantID, want.Alias, got, want)
					}
					return nil
				}); err != nil {
					t.Errorf("the provider stored for %s/%s is gone: %v", want.TargetTenantID, want.Alias, err)
				}
			}

			// server-info offers no sign-in through a stored provider, and publishes the
			// configuration's reads and removals as placed in Business.
			code, raw := h.req(http.MethodGet, "/v1/server-info", "", "", nil)
			var info struct {
				SSOProviders []any `json:"sso_providers"`
				Placement    struct {
					Routes []struct {
						Prefix, Edition string
						Methods         []string
					} `json:"routes"`
				} `json:"placement"`
			}
			if code != http.StatusOK || json.Unmarshal(raw, &info) != nil {
				t.Fatalf("server-info = %d %s", code, raw)
			}
			if len(info.SSOProviders) != 0 {
				t.Errorf("server-info offers a sign-in through single sign-on: %v", info.SSOProviders)
			}
			placed := map[string]bool{}
			for _, row := range info.Placement.Routes {
				if row.Prefix == "/v1/console/sso" && row.Edition == "business" {
					for _, m := range row.Methods {
						placed[m] = true
					}
				}
			}
			for _, method := range []string{"GET", "HEAD", "DELETE", "PUT", "POST"} {
				if !placed[method] {
					t.Errorf("server-info does not place %s /v1/console/sso in Business: %v", method, info.Placement.Routes)
				}
			}
		})
	}
}

// Nothing in the Community build can verify an identity provider's sign-out, so a Community
// start ends the sessions single sign-on minted before the move, and the devices paired from
// them, and keeps every password session. It names, in its log, every account that signs in
// only through an identity provider, with the host-local step that gives it a password.
func TestACommunityStartEndsTheSessionsSingleSignOnMinted(t *testing.T) {
	saved := thisEdition.withoutSingleSignOn
	thisEdition.withoutSingleSignOn = editionPortsForBuild().withoutSingleSignOn
	t.Cleanup(func() { thisEdition.withoutSingleSignOn = saved })
	if thisEdition.withoutSingleSignOn == nil {
		t.Fatal("the Community build does not end the sessions single sign-on minted")
	}
	ctx := t.Context()
	dir := t.TempDir()
	cfg := bootConfig{Engine: "sqlite", DSN: filepath.Join(dir, "move.db"), DataDir: dir, Version: version, Logger: discardLog(), ServeMode: true}
	eng, err := boot(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := eng.authr.BootstrapSuperadmin(ctx, "owner@example.invalid", "owner-fixture-1234")
	if err != nil {
		t.Fatal(err)
	}
	passwordToken, _, err := eng.authr.Login(ctx, "owner@example.invalid", "owner-fixture-1234", "fixture")
	if err != nil {
		t.Fatal(err)
	}

	// As a Business server left them: a stored provider, an account that signs in only through
	// it, a session single sign-on minted for it, a device paired from that session, and an SSO
	// session of the owner, who also has a password.
	var ssoOnly model.User
	var minted, paired, ownerSSO model.AuthSession
	if err := eng.store.AuthMutate(ctx, func(as store.AuthScope) error {
		_, err := as.FederationConfigs().Create(ctx, model.FederationConfig{
			TargetTenantID: auth.GlobalFederationScope, Alias: model.DefaultFederationAlias, Protocol: auth.ProtocolOIDC,
			Status: model.StatusActive, OIDCIssuer: "https://idp.move.example", OIDCClientID: "move-client",
			OIDCClientSecretSealed: ssoRefusedSecrets[0],
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := eng.store.AuthMutate(ctx, func(as store.AuthScope) error {
		var err error
		if ssoOnly, err = as.Users().Create(ctx, model.User{Email: "sso-only@example.invalid", DisplayName: "SSO only",
			Status: model.StatusActive, SsoSubject: "https://idp.move.example\x1fsso-only"}); err != nil {
			return err
		}
		session := func(user model.ID, amr []string, source model.ID) (model.AuthSession, error) {
			cred, err := auth.NewCredential(auth.PrefixSession)
			if err != nil {
				return model.AuthSession{}, err
			}
			return as.Sessions().Create(ctx, model.AuthSession{UserID: user, Selector: cred.Selector, SecretHash: cred.SecretHash,
				ExpiresAt: model.NewTimestamp(time.Now().Add(time.Hour)), AAL: 1, AMR: amr, PairingSourceID: source})
		}
		if minted, err = session(ssoOnly.ID, []string{"sso"}, ""); err != nil {
			return err
		}
		paired, err = session(ssoOnly.ID, nil, minted.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := eng.store.AuthMutate(ctx, func(as store.AuthScope) error {
		cred, err := auth.NewCredential(auth.PrefixSession)
		if err != nil {
			return err
		}
		ownerSSO, err = as.Sessions().Create(ctx, model.AuthSession{UserID: admin.ID, Selector: cred.Selector, SecretHash: cred.SecretHash,
			ExpiresAt: model.NewTimestamp(time.Now().Add(time.Hour)), AAL: 1, AMR: []string{"sso", "mfa"}})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}

	var logged bytes.Buffer
	cfg.Logger = slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelWarn}))
	eng, err = boot(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	if err := eng.store.AuthView(ctx, func(as store.AuthScope) error {
		for name, want := range map[string]model.AuthSession{"the session single sign-on minted": minted, "the device paired from it": paired, "the owner's SSO session": ownerSSO} {
			got, err := as.Sessions().Get(ctx, want.ID)
			if err != nil {
				return err
			}
			if !got.Revoked {
				t.Errorf("%s is still live after a Community start", name)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.authr.Authenticate(ctx, passwordToken); err != nil {
		t.Errorf("the owner's password session ended at a Community start: %v", err)
	}
	for _, want := range []string{"the sessions it minted have ended", ssoOnly.ID.String(), "olivares admin password --email"} {
		if !strings.Contains(logged.String(), want) {
			t.Errorf("the Community start log does not say %q:\n%s", want, logged.String())
		}
	}
	if strings.Contains(logged.String(), admin.ID.String()) {
		t.Errorf("the start names the owner, who has a password, as an account without one:\n%s", logged.String())
	}
	if strings.Contains(logged.String(), ssoOnly.DisplayName) || strings.Contains(logged.String(), ssoOnly.Email) {
		t.Errorf("the start log carries a name or an address, not only the account id:\n%s", logged.String())
	}
	// One audit record per person, naming how many of their sessions ended: the SSO-only
	// account's session and the device paired from it, and the owner's SSO session.
	// Meta is nil on every read path: the stored canonical metadata is what the record says.
	ended := map[model.ID][]string{}
	if err := eng.store.AuthView(ctx, func(as store.AuthScope) error {
		walker, ok := as.Audit().(store.CanonicalWalker)
		if !ok {
			t.Fatal("the audit ledger does not expose its canonical metadata")
		}
		return walker.WalkCanonical(ctx, 1, func(ev model.AuditEvent, canonical string, _ []byte) error {
			if ev.Action != "sso.sessions.ended_without_sso" {
				return nil
			}
			var meta map[string]any
			if err := json.Unmarshal([]byte(canonical), &meta); err != nil {
				return err
			}
			ended[ev.TargetID] = append(ended[ev.TargetID], fmt.Sprint(meta["sessions"]))
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	if want := map[model.ID][]string{ssoOnly.ID: {"2"}, admin.ID: {"1"}}; !reflect.DeepEqual(ended, want) {
		t.Errorf("audit records of the ended sessions = %v, want %v", ended, want)
	}
}
