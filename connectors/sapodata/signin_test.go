// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package sapodata

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/connectors/internal/signin/signintest"
	"github.com/olivaresai/olivares/sdk"
)

const (
	btpClient = "sb-olivares!b1234|it-rt!b56"
	btpSecret = "f00d-client-s3cret$="
	sapRows   = `{"value":[{"@odata.id":"Materials('M1')","Name":"Bolt"}]}`
)

// xsuaa is the token endpoint of a subaccount. valid is the token that works now.
type xsuaa struct {
	asked int
	valid string
}

func (x *xsuaa) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/oauth/token" || r.Method != http.MethodPost || r.FormValue("grant_type") != "client_credentials" ||
		r.FormValue("client_id") != btpClient || r.FormValue("client_secret") != btpSecret {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":"unauthorized","error_description":"Bad credentials"}`)
		return
	}
	x.asked++
	x.valid = fmt.Sprintf("btp-token-%d", x.asked)
	_, _ = fmt.Fprintf(w, `{"access_token":%q,"token_type":"bearer","expires_in":43199,"scope":"uaa.resource"}`, x.valid)
}

func (x *xsuaa) service() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if x.valid == "" || r.Header.Get("Authorization") != "Bearer "+x.valid {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		_, _ = io.WriteString(w, sapRows)
	}
}

func btpSettings(service, tokenURL, credential string) map[string]string {
	return map[string]string{
		"mode": "live", "base_url": service, "service_path": "/odata", "entity_sets": "Materials",
		"auth_scheme": "oauth2_btp", "token_url": tokenURL, "client_id": btpClient, "credential_ref": credential,
	}
}

func openSAP(t *testing.T, settings map[string]string) *Source {
	t.Helper()
	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: settings}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	return s
}

func TestTheClientSecretGoesOnlyToTheTokenEndpoint(t *testing.T) {
	for _, path := range []string{"/oauth/token", "", "/"} {
		t.Run("token_url ending in "+path, func(t *testing.T) {
			x := &xsuaa{}
			login := signintest.Server(t, x)
			service := signintest.Server(t, x.service(), btpSecret)
			s := openSAP(t, btpSettings(service.URL, login.URL+path, btpSecret))
			refs, _, err := s.List(context.Background(), "")
			if err != nil || len(refs) != 1 {
				t.Fatalf("List = %+v, %v; want the material", refs, err)
			}
			x.valid = ""
			if page, err := s.DeltaList(context.Background(), ""); err != nil || len(page.Changes) != 1 {
				t.Errorf("DeltaList after the token was refused = %+v, %v", page, err)
			}
			if x.asked != 2 {
				t.Errorf("%d sign-ins, want 2", x.asked)
			}
		})
	}
}

func TestARefusalSaysWhatSAPAnswered(t *testing.T) {
	x := &xsuaa{}
	login := signintest.Server(t, x)
	service := signintest.Server(t, x.service(), "wr0ng-secret")
	_, _, err := openSAP(t, btpSettings(service.URL, login.URL+"/oauth/token", "wr0ng-secret")).List(context.Background(), "")
	if err == nil || !strings.Contains(err.Error(), "SAP refused the sign-in (HTTP 401): unauthorized: Bad credentials") {
		t.Errorf("error = %v", err)
	}
}

func TestAStoredAccessTokenStillWorks(t *testing.T) {
	jwt := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256"}`)) + ".e30.c2ln"
	x := &xsuaa{valid: jwt}
	service := signintest.Server(t, x.service())
	settings := btpSettings(service.URL, "https://login.example/oauth/token", jwt)
	delete(settings, "client_id")
	if refs, _, err := openSAP(t, settings).List(context.Background(), ""); err != nil || len(refs) != 1 {
		t.Errorf("List = %+v, %v", refs, err)
	}
}

func TestASecretWithoutItsClientIsRefusedBeforeAnyRequest(t *testing.T) {
	settings := btpSettings("https://sap.example", "https://login.example/oauth/token", btpSecret)
	delete(settings, "client_id")
	err := New().Open(context.Background(), sdk.Config{Settings: settings})
	if err == nil || !strings.Contains(err.Error(), "client_id") || strings.Contains(err.Error(), btpSecret) {
		t.Errorf("Open = %v, want client_id asked for", err)
	}
}

func TestBasicTakesThePairPlainOrEncoded(t *testing.T) {
	encoded := base64.StdEncoding.EncodeToString([]byte("reader:pass:word"))
	for _, credential := range []string{"reader:pass:word", encoded} {
		var user, password string
		service := signintest.Server(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			user, password, _ = r.BasicAuth()
			_, _ = io.WriteString(w, sapRows)
		}))
		settings := btpSettings(service.URL, "", credential)
		settings["auth_scheme"] = "basic"
		if _, _, err := openSAP(t, settings).List(context.Background(), ""); err != nil {
			t.Fatal(err)
		}
		if user != "reader" || password != "pass:word" {
			t.Errorf("%q signed in as %q with %q", credential, user, password)
		}
	}
}

// A server that repeats the user and the password in its refusal does not bring them to
// "Test connection". Its code stays, and so does a refusal that repeats neither.
func TestABasicRefusalDoesNotRepeatThePassword(t *testing.T) {
	const user, password = "readerAB12", "passCD34"
	for _, credential := range []string{user + ":" + password, base64.StdEncoding.EncodeToString([]byte(user + ":" + password))} {
		for message, want := range map[string]string{
			"no logon for " + user + " with " + password: "(HTTP 401): LOGON",
			"The user is locked":                         "(HTTP 401): LOGON: The user is locked",
		} {
			service := signintest.Server(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = fmt.Fprintf(w, `{"error":{"code":"LOGON","message":{"value":%q}}}`, message)
			}))
			settings := btpSettings(service.URL, "", credential)
			settings["auth_scheme"] = "basic"
			_, _, err := openSAP(t, settings).List(context.Background(), "")
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("error = %v, want %q", err, want)
			}
			if err != nil && (strings.Contains(err.Error(), user) || strings.Contains(err.Error(), password)) {
				t.Errorf("the credential is in the error: %v", err)
			}
		}
	}
}
