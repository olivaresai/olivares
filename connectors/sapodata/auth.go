// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package sapodata

import (
	"encoding/base64"
	"net/url"
	"strings"

	"github.com/olivaresai/olivares/connectors/internal/signin"
)

const (
	vendor      = "SAP"
	schemeBasic = "basic"
	schemeBTP   = "oauth2_btp"
	tokenPath   = "/oauth/token"
)

// newSession signs in with the configured scheme. With oauth2_btp the client id and secret of
// the XSUAA service key are exchanged at tokenURL for an access token (OAuth 2.0 client
// credentials), and only that token reaches the OData service. A signed token in
// credential_ref is an access token already and is sent as it is.
// https://help.sap.com/docs/connectivity/sap-btp-connectivity-cf/oauth-client-credentials-authentication
func newSession(scheme, tokenURL, clientID, credential string) (*signin.Session, error) {
	if scheme != schemeBTP {
		return signin.Stored(vendor, "Basic", basicPair(credential))
	}
	if credential == "" || signin.IsJWT(credential) {
		return signin.Stored(vendor, "Bearer", credential)
	}
	if clientID == "" {
		return nil, signin.Errorf("%s needs client_id, the clientid of the XSUAA service key, to sign in with the client secret in credential_ref", vendor)
	}
	if u, err := url.Parse(tokenURL); err == nil && strings.Trim(u.Path, "/") == "" {
		tokenURL = strings.TrimRight(tokenURL, "/") + tokenPath // the service key's own "url"
	}
	return signin.ClientSecret(vendor, tokenURL, clientID, credential, "")
}

// basicPair is what Basic authentication sends for "user:password". A pair that is stored
// already encoded has no colon, and is sent as it is.
func basicPair(credential string) string {
	if strings.Contains(credential, ":") {
		return base64.StdEncoding.EncodeToString([]byte(credential))
	}
	return credential
}
