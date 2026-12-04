// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// storeSSOConfig stores the deployment-wide primary SSO configuration through the same
// managed config service the licensed build's PUT /v1/console/sso calls (secrets sealed,
// a blank secret keeps the stored one, an omitted display name keeps the stored one). It
// stands in for that PUT, which is Business, in the tests of what every edition reads.
func storeSSOConfig(t *testing.T, h *harness, in auth.FederationConfigInput) {
	t.Helper()
	actor := auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID(), Superadmin: true, DisplayName: "fixture"}
	svc := auth.NewFederationService(h.st, fakeSealer{}, fakeBuilder, auth.NoFederation{}, nil)
	if _, err := svc.PutConfig(context.Background(), actor, auth.GlobalFederationScope, in); err != nil {
		t.Fatalf("store the SSO config: %v", err)
	}
}

// oidcSSOConfig is a complete, enabled OIDC configuration.
func oidcSSOConfig() auth.FederationConfigInput {
	return auth.FederationConfigInput{
		Protocol: auth.ProtocolOIDC, Enabled: true,
		OIDCIssuer: "https://idp.example", OIDCClientID: "cid", OIDCClientSecret: "test-client-secret",
	}
}
