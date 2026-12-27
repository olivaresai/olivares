// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package sharepoint

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/olivaresai/olivares/connectors/internal/signin"
	"github.com/olivaresai/olivares/sdk"
)

const vendor = "Microsoft"

// clientSecretRe is the form of an application's client secret in Microsoft Entra.
var clientSecretRe = regexp.MustCompile(`^[A-Za-z0-9~._-]{3}[0-9]Q~[A-Za-z0-9~._-]{31,34}$`)

// microsoftDomains hold Microsoft Graph and SharePoint, in the public cloud and in the
// national ones. https://learn.microsoft.com/en-us/graph/deployments
var microsoftDomains = []string{
	"microsoft.com", "microsoft.us", "chinacloudapi.cn", "sharepoint.com", "sharepoint.us", "sharepoint.cn",
}

func isMicrosoft(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	for _, domain := range microsoftDomains {
		if host == domain || strings.HasSuffix(host, "."+domain) {
			return true
		}
	}
	return false
}

// newSession signs in as the application (OAuth 2.0 client credentials) when tenant_id and
// client_id are set, and otherwise sends credential_ref as the access token it is. A signed
// token is always sent as one: a person's own token is never offered as an application's
// secret. Microsoft's own addresses take only a signed token: any other text there can be a
// client secret, whose older form nothing tells apart from a token.
func newSession(cfg sdk.Config, graphBase string) (*signin.Session, error) {
	tenantID, clientID := setting(cfg, "tenant_id"), setting(cfg, "client_id")
	credential := setting(cfg, "credential_ref")
	graph, err := url.Parse(graphBase)
	if err != nil {
		return nil, fmt.Errorf("sharepoint: invalid graph_base: %w", err)
	}
	signed := signin.IsJWT(credential)
	if signed || (tenantID == "" && clientID == "") {
		session, err := signin.Stored(vendor, "Bearer", credential)
		if err == nil && !signed && credential != "" && (isMicrosoft(graph.Hostname()) || clientSecretRe.MatchString(credential)) {
			return nil, signin.Errorf("%s needs tenant_id and client_id to sign in with an application's client secret; without them, credential_ref takes only an access token", vendor)
		}
		return session, err
	}
	loginBase := setting(cfg, "login_base")
	if loginBase == "" {
		loginBase = signin.EntraLogin
	}
	return signin.Entra(vendor, loginBase, tenantID, clientID, credential, graph.Scheme+"://"+graph.Host+"/.default", nil)
}
