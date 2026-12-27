// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package salesforce

import (
	"net/url"
	"strings"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/keyguard"
	"github.com/olivaresai/olivares/connectors/internal/signin"
)

const (
	vendor    = "Salesforce"
	tokenPath = "/services/oauth2/token"
	loginHost = "login.salesforce.com"
	testHost  = "test.salesforce.com"
	// assertionLifetime is how long a signed request for a token is good for.
	assertionLifetime = 3 * time.Minute
)

// newSession signs in with the OAuth 2.0 JWT bearer flow: the private key signs a request for
// a token that names the connected app and the user, and only that request is sent. A
// credential that is not a private key is an access token and is sent as it was stored.
// https://help.salesforce.com/s/articleView?id=sf.remoteaccess_oauth_jwt_flow.htm
func newSession(loginURL, clientID, username, credential string) (*signin.Session, error) {
	if !keyguard.IsPrivateKey(credential) {
		return signin.Stored(vendor, "Bearer", credential)
	}
	key, err := signin.ParseKey(vendor, credential)
	if err != nil {
		return nil, err
	}
	if clientID == "" || username == "" {
		return nil, signin.Errorf("%s needs client_id and username to sign in with a private key", vendor)
	}
	loginURL = strings.TrimSuffix(loginURL, tokenPath)
	audience := audienceOf(loginURL)
	return signin.Exchange{
		Vendor: vendor,
		URL:    loginURL + tokenPath,
		Form: func(now time.Time) (url.Values, error) {
			assertion, err := signin.SignJWT(key, map[string]any{
				"iss": clientID, "sub": username, "aud": audience, "exp": now.Add(assertionLifetime).Unix(),
			})
			if err != nil {
				return nil, err
			}
			return url.Values{
				"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"},
				"assertion":  {assertion},
			}, nil
		},
	}.Session(), nil
}

// audienceOf is the authorization server the signed request is for. An organization's own
// address (My Domain) signs in for login.salesforce.com, and that of a sandbox for
// test.salesforce.com; an Experience Cloud site is its own.
func audienceOf(loginURL string) string {
	u, err := url.Parse(loginURL)
	if err != nil {
		return loginURL
	}
	host := strings.ToLower(u.Hostname())
	switch {
	case host == testHost || strings.HasSuffix(host, ".sandbox.my.salesforce.com"):
		return "https://" + testHost
	case host == loginHost || strings.HasSuffix(host, ".my.salesforce.com"):
		return "https://" + loginHost
	}
	return loginURL
}
