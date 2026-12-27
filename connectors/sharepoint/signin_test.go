// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package sharepoint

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
	msTenant = "11111111-2222-3333-4444-555555555555"
	msApp    = "66666666-7777-8888-9999-000000000000"
	// msSecret has the form of an application's client secret and is not one.
	msSecret = "aB1" + "8Q~" + "exampleexampleexampleexample.exam"
	msItems  = `{"value":[{"id":"01ITEM","name":"Plan.docx"}]}`
)

// graphAPI takes only a token of the client credentials flow. valid is the token that works
// now.
type graphAPI struct {
	t     *testing.T
	url   string
	asked int
	valid string
}

func (g *graphAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/"+msTenant+"/") {
		if r.URL.Path != "/"+msTenant+"/oauth2/v2.0/token" || r.Method != http.MethodPost ||
			r.FormValue("grant_type") != "client_credentials" || r.FormValue("client_id") != msApp ||
			r.FormValue("client_secret") != msSecret || r.FormValue("scope") != g.url+"/.default" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"error":"invalid_client","error_description":"AADSTS7000215: Invalid client secret provided.\r\nTrace ID: 0"}`)
			return
		}
		g.asked++
		g.valid = fmt.Sprintf("graph-token-%d", g.asked)
		_, _ = fmt.Fprintf(w, `{"token_type":"Bearer","expires_in":3599,"access_token":%q}`, g.valid)
		return
	}
	if strings.Contains(r.Header.Get("Authorization"), msSecret) {
		g.t.Error("Microsoft Graph was sent the client secret")
	}
	if g.valid == "" || r.Header.Get("Authorization") != "Bearer "+g.valid {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":{"code":"InvalidAuthenticationToken","message":"Access token has expired or is not yet valid."}}`)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/content") {
		_, _ = io.WriteString(w, "the plan")
		return
	}
	_, _ = io.WriteString(w, msItems)
}

func graphSettings(url, credential string) map[string]string {
	return map[string]string{
		"mode": "live", "site_id": "site", "tenant_id": msTenant, "client_id": msApp, "credential_ref": credential,
		"graph_base": url + "/v1.0", "login_base": url,
	}
}

func openGraph(t *testing.T, settings map[string]string) *Source {
	t.Helper()
	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: settings}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	return s
}

func TestTheClientSecretIsExchangedForAToken(t *testing.T) {
	g := &graphAPI{t: t}
	srv := signintest.Server(t, g)
	g.url = srv.URL
	s := openGraph(t, graphSettings(srv.URL, msSecret))
	ctx := context.Background()

	refs, _, err := s.List(ctx, "")
	if err != nil || len(refs) != 1 {
		t.Fatalf("List = %+v, %v; want the file", refs, err)
	}
	if doc, err := s.Fetch(ctx, refs[0].DocID); err != nil || doc.Body != "the plan" {
		t.Errorf("Fetch = %q, %v", doc.Body, err)
	}
	if g.asked != 1 {
		t.Errorf("%d sign-ins for two requests, want 1", g.asked)
	}
	g.valid = ""
	if page, err := s.DeltaList(ctx, ""); err != nil || len(page.Changes) != 1 {
		t.Errorf("DeltaList after the token was refused = %+v, %v", page, err)
	}
	if g.asked != 2 {
		t.Errorf("%d sign-ins after the token was refused, want 2", g.asked)
	}
}

func TestARefusalSaysWhatMicrosoftAnswered(t *testing.T) {
	g := &graphAPI{t: t}
	srv := signintest.Server(t, g)
	g.url = srv.URL
	_, _, err := openGraph(t, graphSettings(srv.URL, "wr0ng-secret")).List(context.Background(), "")
	if err == nil || !strings.Contains(err.Error(), "Microsoft refused the sign-in (HTTP 401): invalid_client: AADSTS7000215") {
		t.Errorf("error = %v", err)
	}
	if err != nil && strings.Contains(err.Error(), "wr0ng") {
		t.Errorf("the secret is in the error: %v", err)
	}
}

func TestAStoredTokenStillWorks(t *testing.T) {
	jwt := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256"}`)) + ".e30.c2ln"
	for name, tc := range map[string]struct {
		token string
		app   bool
	}{"alone": {"opaque-token", false}, "with the application's settings": {jwt, true}} {
		t.Run(name, func(t *testing.T) {
			g := &graphAPI{t: t, valid: tc.token}
			srv := signintest.Server(t, g)
			settings := graphSettings(srv.URL, tc.token)
			if !tc.app {
				delete(settings, "tenant_id")
				delete(settings, "client_id")
			}
			if refs, _, err := openGraph(t, settings).List(context.Background(), ""); err != nil || len(refs) != 1 {
				t.Errorf("List = %+v, %v", refs, err)
			}
			if g.asked != 0 {
				t.Error("a stored token was exchanged")
			}
		})
	}
}

func TestASecretWithoutItsApplicationIsRefusedBeforeAnyRequest(t *testing.T) {
	for _, missing := range [][]string{{"tenant_id"}, {"client_id"}, {"tenant_id", "client_id"}} {
		settings := graphSettings("https://graph.example", msSecret)
		for _, key := range missing {
			delete(settings, key)
		}
		err := New().Open(context.Background(), sdk.Config{Settings: settings})
		if err == nil || !strings.Contains(err.Error(), missing[0]) || strings.Contains(err.Error(), msSecret) {
			t.Errorf("without %v: Open = %v", missing, err)
		}
	}
}

// An older client secret looks like any other text. On Microsoft's own addresses only a
// signed token is taken without tenant_id and client_id.
func TestMicrosoftIsSentOnlyASignedTokenWithoutTheApplication(t *testing.T) {
	const older = "k3y/Example+secret=of.an[older]form?"
	jwt := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256"}`)) + ".e30.c2ln"
	for _, base := range []string{"", "https://graph.microsoft.com/v1.0", "https://GRAPH.microsoft.us./v1.0", "https://microsoftgraph.chinacloudapi.cn/v1.0"} {
		settings := graphSettings("", older)
		settings["graph_base"] = base
		delete(settings, "login_base")
		delete(settings, "tenant_id")
		delete(settings, "client_id")
		err := New().Open(context.Background(), sdk.Config{Settings: settings})
		if err == nil || !strings.Contains(err.Error(), "needs tenant_id and client_id") || strings.Contains(err.Error(), older) {
			t.Errorf("graph_base %q with an older secret: Open = %v", base, err)
		}
		settings["credential_ref"] = jwt
		if err := New().Open(context.Background(), sdk.Config{Settings: settings}); err != nil {
			t.Errorf("graph_base %q with a signed token: Open = %v", base, err)
		}
	}
	for host, want := range map[string]bool{"microsoft.com": true, "contoso.sharepoint.com": true, "notmicrosoft.com": false, "microsoft.com.example": false} {
		if isMicrosoft(host) != want {
			t.Errorf("isMicrosoft(%q) = %v", host, !want)
		}
	}
}
