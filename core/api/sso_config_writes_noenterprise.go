// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package api

import (
	"net/http"

	"github.com/olivaresai/olivares/core/auth"
)

// Sign-in with an organization's identity provider is Business (EDITIONS I4). The Community
// build does not carry the save and test handlers: each answers the route gate's own 403
// edition_required.
var ssoConfigWriteRefusal = placedRouteRefusal("sso")

// RefuseSingleSignOn is called by the composition root of the Community build, which does not
// carry single sign-on (rule 5): every other SSO route answers the same 403 edition_required
// naming Business, reading and removing a stored configuration, the sign-in start and callback,
// the SAML metadata and the OIDC back-channel logout (ssoRefusal), and server-info offers no
// sign-in through a stored provider. The route gate refuses the configuration's reads and
// removals as well, so server-info publishes them as placed. What was stored stays in the store
// and in a backup, read again with a license. Nothing here can verify an identity provider's
// sign-out, so the Community build ends the sessions single sign-on minted when it starts
// (cmd/olivares endSingleSignOnAtStart).
func RefuseSingleSignOn() {
	ssoRefusal = ssoConfigWriteRefusal
	routeReadsRefusedBelow["/v1/console/sso"] = true
}

func (*Server) handlePutSSOConfig(w http.ResponseWriter, _ *http.Request, _ ModuleContext) {
	writeEditionRouteRefusal(w, ssoConfigWriteRefusal)
}

func (*Server) handleTestSSOConfig(w http.ResponseWriter, _ *http.Request, _ ModuleContext) {
	writeEditionRouteRefusal(w, ssoConfigWriteRefusal)
}

func (*Server) handleGlobalSSOClaims(w http.ResponseWriter, _ *http.Request, _ ModuleContext) {
	writeEditionRouteRefusal(w, ssoConfigWriteRefusal)
}
func (*Server) handleTenantSSOClaims(w http.ResponseWriter, _ *http.Request, _ ModuleContext) {
	writeEditionRouteRefusal(w, ssoConfigWriteRefusal)
}
func (*Server) recordSSOClaims(*http.Request, auth.ResolvedIdP, auth.FederatedIdentity, string) {}
