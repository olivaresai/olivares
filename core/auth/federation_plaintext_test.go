// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func samlInput(metadata, sso string) auth.FederationConfigInput {
	return auth.FederationConfigInput{
		Protocol: auth.ProtocolSAML, Enabled: true,
		SAMLMetadataURL: metadata, SAMLIDPSSOURL: sso,
		// Neither is where the provider is reached: a name, and this server's own address.
		SAMLEntityID: "http://sp.example/entity", SAMLACSURL: "http://sp.example/acs",
	}
}

// TestANewIdentityProviderNeedsTLS: an identity provider is reached over https://, or over
// http:// on this machine. Any other address is refused with the remedy, on saving and on the
// connection test, and nothing is stored.
func TestANewIdentityProviderNeedsTLS(t *testing.T) {
	const https = "https://idp.example"
	cases := []struct {
		name    string
		in      auth.FederationConfigInput
		refused string
	}{
		{"oidc over http", oidcInput("http://idp.example", true), "the issuer"},
		{"oidc over http, staged", oidcInput("http://idp.example", false), "the issuer"},
		{"oidc over http with a port", oidcInput("http://10.0.0.7:8080/realms/corp", true), "the issuer"},
		{"oidc over http in capitals", oidcInput("HTTP://idp.example", true), "the issuer"},
		{"oidc over http after a space", oidcInput(" http://idp.example", true), "the issuer"},
		{"a name that only starts like this machine's", oidcInput("http://localhost.example", true), "the issuer"},
		{"this machine's name as the user of another host", oidcInput("http://localhost@idp.example", true), "the issuer"},
		{"saml metadata over http", samlInput("http://idp.example/metadata", https+"/sso"), "metadata_url"},
		{"saml sign-in page over http", samlInput(https+"/metadata", "http://idp.example/sso"), "idp_sso_url"},

		{"oidc over ftp", oidcInput("ftp://idp.example", true), "the issuer"},
		{"oidc over ftp on this machine", oidcInput("ftp://127.0.0.1", true), "the issuer"},
		{"oidc without a scheme", oidcInput("idp.example", true), "the issuer"},
		{"oidc over https with no host", oidcInput("https://", true), "the issuer"},
		{"oidc over https with only a port", oidcInput("https://:8443/realms/corp", true), "the issuer"},
		{"oidc at an address that does not parse", oidcInput("https://idp.example/%zz", true), "the issuer"},
		{"saml metadata in a file", samlInput("file:///etc/idp.xml", https+"/sso"), "metadata_url"},
		{"saml sign-in page that is a script", samlInput(https+"/metadata", "javascript:alert(1)"), "idp_sso_url"},

		{"oidc over https in capitals", oidcInput("HTTPS://idp.example", true), ""},
		{"oidc over https", oidcInput(https, true), ""},
		{"oidc on this machine", oidcInput("http://127.0.0.1:18080", true), ""},
		{"oidc on this machine by name", oidcInput("http://localhost:18080", true), ""},
		{"oidc on this machine over IPv6", oidcInput("http://[::1]:18080", true), ""},
		{"saml over https", samlInput(https+"/metadata", https+"/sso"), ""},
	}
	ctx := context.Background()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			svc := u4Svc(t, nil)
			_, saved := svc.PutConfig(ctx, fedTestActor(), auth.GlobalFederationScope, c.in)
			tested := svc.TestConfig(ctx, auth.GlobalFederationScope, c.in)
			view, err := svc.GetConfig(ctx, auth.GlobalFederationScope)
			if err != nil {
				t.Fatalf("read the provider: %v", err)
			}
			if c.refused == "" {
				if saved != nil || tested != nil || !view.Configured {
					t.Fatalf("save = %v, test = %v, stored %t; want the provider saved", saved, tested, view.Configured)
				}
				return
			}
			for step, err := range map[string]error{"save": saved, "test": tested} {
				if !errors.Is(err, auth.ErrBadFederationConfig) || !strings.Contains(err.Error(), c.refused+" must be an https:// address") {
					t.Errorf("%s = %v; want the refusal that names %s and the remedy", step, err, c.refused)
				}
			}
			if view.Configured {
				t.Fatal("a refused provider was stored")
			}
		})
	}
}

// TestAStoredPlaintextProviderKeepsWorking: a provider saved over http:// by an earlier
// version still signs people in, is read, tested and edited at the address it has. Another
// http:// address is refused, and so is the old one once the provider moved to https://.
func TestAStoredPlaintextProviderKeepsWorking(t *testing.T) {
	const old = "http://idp.example"
	for _, engine := range store.SupportedEngines() {
		t.Run(string(engine), func(t *testing.T) {
			ctx := context.Background()
			st := openScopeStore(t, engine)
			svc := auth.NewFederationService(st, fedTestSealer{}, fedTestBuilder, auth.NoFederation{}, nil)
			scope := auth.GlobalFederationScope
			mustPut(t, svc, scope, oidcInput("https://idp.example", true))
			storeAt := func(address string) {
				t.Helper()
				if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
					rows, _, err := as.FederationConfigs().List(ctx, model.Query{})
					if err != nil {
						return err
					}
					if len(rows) != 1 {
						t.Fatalf("%d providers stored, want 1", len(rows))
					}
					rows[0].OIDCIssuer = address
					_, err = as.FederationConfigs().Update(ctx, rows[0])
					return err
				}); err != nil {
					t.Fatalf("store the address %s: %v", address, err)
				}
			}
			storeAt(old) // the row as 1.0 stored it

			edit := oidcInput(old, true)
			edit.OIDCClientSecret = "" // blank keeps the stored one
			name := "Corporate sign-in"
			edit.DisplayName = &name
			if err := svc.TestConfig(ctx, scope, edit); err != nil {
				t.Fatalf("test the stored provider: %v", err)
			}
			mustPut(t, svc, scope, edit)
			view, err := svc.GetConfig(ctx, scope)
			if err != nil || view.OIDCIssuer != old || view.DisplayName != name || view.Status != string(model.StatusActive) {
				t.Fatalf("the stored provider reads as %+v, %v; want it active at %s with its new name", view, err, old)
			}
			if fed, _ := svc.ResolveLogin(ctx, auth.SelectionInput{}); fed.Protocol() != auth.ProtocolOIDC {
				t.Fatalf("a sign-in resolves to %q, want the stored provider", fed.Protocol())
			}

			for step, in := range map[string]auth.FederationConfigInput{
				"another issuer":    oidcInput("http://other.example", true),
				"the SAML protocol": samlInput(old, old),
			} {
				if _, err := svc.PutConfig(ctx, fedTestActor(), scope, in); !errors.Is(err, auth.ErrBadFederationConfig) {
					t.Errorf("%s over http = %v; want it refused", step, err)
				}
			}
			mustPut(t, svc, scope, oidcInput("https://idp.example", true))
			if _, err := svc.PutConfig(ctx, fedTestActor(), scope, oidcInput(old, true)); !errors.Is(err, auth.ErrBadFederationConfig) {
				t.Fatalf("going back to http = %v; want it refused", err)
			}

			// Only http:// was ever a working address: what is stored otherwise is not kept.
			for _, address := range []string{"ftp://idp.example", "javascript:alert(1)", "http://", "https://"} {
				storeAt(address)
				if _, err := svc.PutConfig(ctx, fedTestActor(), scope, oidcInput(address, true)); !errors.Is(err, auth.ErrBadFederationConfig) {
					t.Errorf("saving the stored %s again = %v; want it refused", address, err)
				}
			}
		})
	}
}
