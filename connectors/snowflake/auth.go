// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package snowflake

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/keyguard"
	"github.com/olivaresai/olivares/connectors/internal/signin"
)

const (
	vendor = "Snowflake"
	// jwtLifetime is under the hour that Snowflake allows from the moment of issue.
	jwtLifetime = 55 * time.Minute
)

// auth is how the SQL API is signed in to: with a JWT signed here for a private key, or with
// a token as it was stored.
type auth struct {
	session *signin.Session
	// tokenType names the kind of token for Snowflake. A stored one can be a JWT, an OAuth
	// token or a programmatic access token: it is left out, and Snowflake looks at the token.
	tokenType string
}

// newAuth signs in as Snowflake's key-pair authentication asks: the private key signs a JWT
// that names the account, the user and the public key, and only the JWT is sent.
// https://docs.snowflake.com/en/developer-guide/sql-api/authenticating
func newAuth(account, user, credential string) (auth, error) {
	if !keyguard.IsPrivateKey(credential) {
		session, err := signin.Stored(vendor, "Bearer", credential)
		return auth{session: session}, err
	}
	key, err := signin.ParseKey(vendor, credential)
	if err != nil {
		return auth{}, err
	}
	public, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return auth{}, signin.Errorf("%s sign-in: the private key has no usable public key", vendor)
	}
	fingerprint := sha256.Sum256(public)
	subject := jwtAccount(account) + "." + strings.ToUpper(user)
	issuer := subject + ".SHA256:" + base64.StdEncoding.EncodeToString(fingerprint[:])
	mint := func(context.Context) (signin.Token, error) {
		now := time.Now()
		expires := now.Add(jwtLifetime)
		signed, err := signin.SignJWT(key, map[string]any{
			"iss": issuer, "sub": subject, "iat": now.Unix(), "exp": expires.Unix(),
		})
		return signin.Token{Value: signed, Expires: expires}, err
	}
	return auth{session: signin.Minted(vendor, mint), tokenType: "KEYPAIR_JWT"}, nil
}

// jwtAccount is the account as the JWT names it: in upper case and, for an account locator,
// without the region and cloud that follow it in the address.
func jwtAccount(account string) string {
	separator := "."
	if strings.Contains(account, ".global") {
		separator = "-"
	}
	name, _, _ := strings.Cut(account, separator)
	return strings.ToUpper(name)
}

func (lc *liveClient) do(req *http.Request) (*http.Response, error) {
	if lc.auth.tokenType != "" {
		req.Header.Set("X-Snowflake-Authorization-Token-Type", lc.auth.tokenType)
	}
	resp, err := lc.auth.session.Do(lc.http, req)
	if err != nil {
		return nil, fmt.Errorf("snowflake: request: %w", err)
	}
	return resp, nil
}
