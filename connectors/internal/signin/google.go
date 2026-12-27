// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package signin

import (
	"encoding/json"
	"net/url"
	"strings"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/keyguard"
)

// GoogleTokenURL is where Google gives a service account its tokens.
const GoogleTokenURL = "https://oauth2.googleapis.com/token"

// Google is a sign-in to a Google API. credential is the JSON key file of a service
// account: its private key signs each request for a token, good for one hour, with scope.
// The requests go to tokenURL, which is GoogleTokenURL outside of tests, and never to the
// token_uri of the file: whoever stores the file would choose where the engine calls.
// Anything else is an access token and is sent as it was stored.
// https://developers.google.com/identity/protocols/oauth2/service-account
func Google(vendor, tokenURL, credential, scope string) (*Session, error) {
	if !strings.HasPrefix(strings.TrimSpace(credential), "{") {
		if keyguard.IsPrivateKey(credential) {
			return nil, Errorf("%s needs the service account's whole JSON key file, not only its private key", vendor)
		}
		return Stored(vendor, "Bearer", credential)
	}
	var file struct {
		Type       string `json:"type"`
		Email      string `json:"client_email"`
		PrivateKey string `json:"private_key"`
	}
	// The parser's own error can quote the file: it is left out.
	if json.Unmarshal([]byte(credential), &file) != nil || file.Type != "service_account" || file.Email == "" || file.PrivateKey == "" {
		return nil, Errorf("%s takes an access token or the JSON key file of a service account", vendor)
	}
	key, err := ParseKey(vendor, file.PrivateKey)
	if err != nil {
		return nil, err
	}
	return Exchange{Vendor: vendor, URL: tokenURL, Form: func(now time.Time) (url.Values, error) {
		assertion, err := SignJWT(key, map[string]any{
			"iss": file.Email, "scope": scope, "aud": tokenURL,
			"iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
		})
		if err != nil {
			return nil, err
		}
		return url.Values{
			"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"},
			"assertion":  {assertion},
		}, nil
	}}.Session(), nil
}
