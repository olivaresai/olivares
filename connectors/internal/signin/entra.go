// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package signin

import (
	"net/http"
	"regexp"

	"github.com/olivaresai/olivares/connectors/internal/content"
)

// EntraLogin is where applications sign in to Microsoft's public cloud.
const EntraLogin = "https://login.microsoftonline.com"

// entraTenant is a tenant's id or one of its domain names.
var entraTenant = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,253}$`)

// Entra is a sign-in to Microsoft Entra as an application with its client secret. client
// sends the request for a token; nil is the client of the live sources.
// https://learn.microsoft.com/en-us/entra/identity-platform/v2-oauth2-client-creds-grant-flow
func Entra(vendor, loginBase, tenantID, clientID, secret, scope string, client *http.Client) (*Session, error) {
	if tenantID == "" || clientID == "" {
		return nil, Errorf("%s needs both tenant_id and client_id", vendor)
	}
	if !entraTenant.MatchString(tenantID) {
		return nil, Errorf("tenant_id is the tenant's ID or its domain name")
	}
	loginBase, err := content.ValidateBaseURL(loginBase)
	if err != nil {
		return nil, Errorf("%s sign-in: the sign-in address is not an https address", vendor)
	}
	x, err := clientSecret(vendor, loginBase+"/"+tenantID+"/oauth2/v2.0/token", clientID, secret, scope)
	if err != nil {
		return nil, err
	}
	x.Client = client
	return x.Session(), nil
}
