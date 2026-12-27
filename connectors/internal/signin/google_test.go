// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package signin_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/signin"
	"github.com/olivaresai/olivares/connectors/internal/signin/signintest"
)

func keyFile(t *testing.T, fields map[string]string) string {
	t.Helper()
	b, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A service account's key signs the request for a token and is not sent. The address that the
// key file names is not called: only the one the source gives is.
func TestGoogleServiceAccount(t *testing.T) {
	key := signintest.NewKey(t)
	const scope = "https://www.googleapis.com/auth/drive.readonly"
	elsewhere := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("the key file's own address was called: %s %s", r.Method, r.URL)
	}))
	defer elsewhere.Close()
	var srv *httptest.Server
	srv = signintest.Server(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/token" {
			if r.Header.Get("Authorization") != "Bearer minted" {
				w.WriteHeader(http.StatusUnauthorized)
			}
			return
		}
		claims, ok := key.Claims(r.FormValue("assertion"))
		iat, _ := claims["iat"].(float64)
		exp, _ := claims["exp"].(float64)
		if !ok || r.FormValue("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" ||
			claims["iss"] != "reader@project.example" || claims["scope"] != scope || claims["aud"] != srv.URL+"/token" ||
			exp-iat != time.Hour.Seconds() {
			t.Errorf("claims = %v (signed %v)", claims, ok)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"minted","expires_in":3599,"token_type":"Bearer"}`))
	}), key.PEM, key.OneLine)
	s, err := signin.Google("Google Drive", srv.URL+"/token", keyFile(t, map[string]string{
		"type": "service_account", "client_email": "reader@project.example", "private_key": key.PEM, "token_uri": elsewhere.URL + "/token",
	}), scope)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodGet, srv.URL+"/files", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := s.Do(srv.Client(), req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
}

func TestGoogleRefusesWhatIsNotACredential(t *testing.T) {
	key := signintest.NewKey(t)
	for name, credential := range map[string]string{
		"a bare private key": key.PEM,
		"another file":       keyFile(t, map[string]string{"type": "external_account"}),
		"no key":             keyFile(t, map[string]string{"type": "service_account", "client_email": "a@b.example"}),
		"cut short":          `{"type":"service_account","private_key":"` + key.OneLine,
	} {
		s, err := signin.Google("Google Drive", signin.GoogleTokenURL, credential, "scope")
		if err == nil || s != nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		if strings.Contains(err.Error(), key.OneLine[:40]) {
			t.Errorf("%s: the error quotes the key", name)
		}
	}
}
