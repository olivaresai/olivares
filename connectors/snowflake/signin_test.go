// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package snowflake

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/signin/signintest"
	"github.com/olivaresai/olivares/sdk"
)

const (
	docsRow   = `{"resultSetMetaData":{"rowType":[{"name":"ID"},{"name":"TITLE"}]},"data":[["1","First"]]}`
	badJWT    = `{"code":"390144","message":"JWT token is invalid. [4f1c]"}`
	aSnowUser = "Reader"
)

// snowflakeAPI takes only what the documentation of key-pair authentication describes.
func snowflakeAPI(key signintest.Key, account string, seen *[]string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		public, _ := x509.MarshalPKIXPublicKey(&key.PublicKey)
		fingerprint := sha256.Sum256(public)
		subject := account + "." + strings.ToUpper(aSnowUser)
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		claims, ok := key.Claims(token)
		issued, _ := claims["iat"].(float64)
		expires, _ := claims["exp"].(float64)
		now := float64(time.Now().Unix())
		if !ok || claims["sub"] != subject ||
			claims["iss"] != subject+".SHA256:"+base64.StdEncoding.EncodeToString(fingerprint[:]) ||
			issued > now+1 || expires <= now || expires > issued+3600 ||
			r.Header.Get("X-Snowflake-Authorization-Token-Type") != "KEYPAIR_JWT" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, badJWT)
			return
		}
		*seen = append(*seen, token)
		_, _ = io.WriteString(w, docsRow)
	}
}

func openAt(t *testing.T, url, account, credential string) *Source {
	t.Helper()
	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"mode": "live", "account": account, "user": aSnowUser, "tables": "DOCS", "credential_ref": credential,
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	s.live.baseURL = url
	return s
}

func TestThePrivateKeySignsInAndStaysHere(t *testing.T) {
	key := signintest.NewKey(t)
	for form, credential := range map[string]string{"with line breaks": key.PEM, "on one line": key.OneLine} {
		for account, name := range map[string]string{
			"myorg-myaccount":                 "MYORG-MYACCOUNT",
			"xy12345.us-east-1":               "XY12345",
			"xy12345-abc.global":              "XY12345",
			"xy12345.west-europe.privatelink": "XY12345",
		} {
			t.Run(form+" "+account, func(t *testing.T) {
				var seen []string
				srv := signintest.Server(t, snowflakeAPI(key, name, &seen), credential, key.OneLine)
				s := openAt(t, srv.URL, account, credential)
				for range 2 {
					refs, _, err := s.List(context.Background(), "")
					if err != nil || len(refs) != 1 || refs[0].Title != "First" {
						t.Fatalf("List = %+v, %v; want the row", refs, err)
					}
				}
				if len(seen) == 2 && seen[0] != seen[1] {
					t.Error("the token was not kept for the second request")
				}
			})
		}
	}
}

func TestARefusalSaysWhatSnowflakeAnswered(t *testing.T) {
	key := signintest.NewKey(t)
	srv := signintest.Server(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, badJWT)
	}), key.PEM)
	_, _, err := openAt(t, srv.URL, "acme", key.PEM).List(context.Background(), "")
	if err == nil || !strings.Contains(err.Error(), "Snowflake refused") || !strings.Contains(err.Error(), "390144: JWT token is invalid.") {
		t.Errorf("error = %v", err)
	}
}

func TestAStoredTokenStillWorks(t *testing.T) {
	var got http.Header
	srv := signintest.Server(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		_, _ = io.WriteString(w, docsRow)
	}))
	if _, _, err := openAt(t, srv.URL, "acme", "stored-token").List(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	if got.Get("Authorization") != "Bearer stored-token" {
		t.Errorf("Authorization = %q", got.Get("Authorization"))
	}
}

func TestAKeyThatCannotSignIsRefusedBeforeAnyRequest(t *testing.T) {
	key := signintest.NewKey(t)
	s := New()
	err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"mode": "live", "account": "acme", "user": aSnowUser, "tables": "DOCS",
		"credential_ref": strings.ReplaceAll(key.PEM, "PRIVATE KEY", "ENCRYPTED "+"PRIVATE KEY"),
	}})
	if err == nil || !strings.Contains(err.Error(), "passphrase") {
		t.Errorf("Open = %v, want the passphrase named", err)
	}
}
