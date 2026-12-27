// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package cloudqueue

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/signin"
	"github.com/olivaresai/olivares/connectors/internal/signin/signintest"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

// A bus configured with a service account's key file keeps working after the first token
// ends: the key signs the request for the next one, and is not sent.
func TestPubSubSignsInWithAServiceAccount(t *testing.T) {
	key := signintest.NewKey(t)
	tokens, published := 0, 0
	var srv *httptest.Server
	srv = signintest.Server(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			claims, ok := key.Claims(r.FormValue("assertion"))
			if !ok || claims["iss"] != "bus@project.example" || claims["scope"] != pubsubScope || claims["aud"] != srv.URL+"/token" {
				t.Errorf("claims = %v (signed %v)", claims, ok)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			tokens++
			_, _ = fmt.Fprintf(w, `{"access_token":"minted-%d","expires_in":3599}`, tokens)
			return
		}
		// Only the newest token is good: the others have ended.
		if r.Header.Get("Authorization") != fmt.Sprintf("Bearer minted-%d", tokens) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/topics"):
			_, _ = w.Write([]byte(`{"topics":[{"name":"projects/demo/topics/orders"}]}`))
		case strings.HasSuffix(r.URL.Path, "/subscriptions"):
			_, _ = w.Write([]byte(`{}`))
		case strings.HasSuffix(r.URL.Path, "/topics/alerts:publish"):
			var body pubsubPublishRequest
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Messages) != 1 {
				t.Errorf("publish = %+v, %v", body, err)
			}
			published++
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}), key.PEM, key.OneLine)
	tokenURL = srv.URL + "/token"
	t.Cleanup(func() { tokenURL = signin.GoogleTokenURL })
	file, err := json.Marshal(map[string]string{
		"type": "service_account", "client_email": "bus@project.example", "private_key": key.PEM,
	})
	if err != nil {
		t.Fatal(err)
	}

	s := openGCPSource(t, srv.URL, map[string]string{cfgAccessToken: string(file)})
	for range 2 {
		sink := &fakeSink{}
		if err := s.Gather(context.Background(), sink); err != nil {
			t.Fatal(err)
		}
		if len(sink.edges()) != 1 || len(sink.findings()) != 0 {
			t.Errorf("Gather = %+v", sink.obs)
		}
		tokens++ // the token in use ends
	}

	o := NewOutput()
	if err := o.Open(context.Background(), sdk.Config{Settings: map[string]string{
		cfgProvider: providerGCP, cfgProject: "demo", cfgEgressTarget: "alerts",
		cfgAccessToken: string(file), cfgPubSubEndpoint: srv.URL,
	}}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := o.Notify(context.Background(), sdk.Notification{
			Type: "finding.reported", Title: "t", Body: "b", Severity: model.SeverityMedium, Tenant: "acme", Time: time.Now(),
		}); err != nil {
			t.Fatal(err)
		}
		tokens++
	}
	if published != 2 {
		t.Errorf("published = %d, want 2", published)
	}
}

// A redirect to another address is refused, and the token is not sent there.
func TestPubSubRefusesARedirectToAnotherAddress(t *testing.T) {
	elsewhere := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("another address was called: %s %s", r.Method, r.URL)
	}))
	defer elsewhere.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	defer srv.Close()

	sink := &fakeSink{}
	if err := openGCPSource(t, srv.URL, nil).Gather(context.Background(), sink); err != nil {
		t.Fatal(err)
	}
	if len(sink.edges()) != 0 || len(sink.findings()) != 2 {
		t.Errorf("Gather = %+v, want one finding for the topics and one for the subscriptions", sink.obs)
	}

	o := NewOutput()
	if err := o.Open(context.Background(), sdk.Config{Settings: map[string]string{
		cfgProvider: providerGCP, cfgProject: "demo", cfgEgressTarget: "alerts",
		cfgAccessToken: gcpTestToken, cfgPubSubEndpoint: srv.URL,
	}}); err != nil {
		t.Fatal(err)
	}
	if err := o.Notify(context.Background(), sdk.Notification{
		Type: "finding.reported", Title: "t", Body: "b", Severity: model.SeverityMedium, Tenant: "acme", Time: time.Now(),
	}); err == nil {
		t.Error("a notification that was redirected counts as sent")
	}
}

// A private key alone is refused when the bus is opened, before any request.
func TestPubSubRefusesABarePrivateKey(t *testing.T) {
	key := signintest.NewKey(t)
	settings := map[string]string{cfgProvider: providerGCP, cfgProject: "demo", cfgAccessToken: key.PEM, cfgEgressTarget: "alerts"}
	if err := New().Open(context.Background(), sdk.Config{Settings: settings}); err == nil {
		t.Error("the source took a private key as a token")
	}
	if err := NewOutput().Open(context.Background(), sdk.Config{Settings: settings}); err == nil {
		t.Error("the destination took a private key as a token")
	}
}
