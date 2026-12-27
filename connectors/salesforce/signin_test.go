// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package salesforce

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/contentsource"
	"github.com/olivaresai/olivares/connectors/internal/signin/signintest"
	"github.com/olivaresai/olivares/sdk"
)

const (
	sfApp    = "3MVG9consumer.key"
	sfPerson = "reader@example.com"
	sfRow    = `{"done":true,"records":[{"Id":"001000000000001AAA","Name":"Acme","OwnerId":"005000000000001AAA","SystemModstamp":"2026-01-02T03:04:05.000+0000"}]}`
	sfRecs   = `{"Id":"001000000000001AAA","OwnerId":"005000000000001AAA"}`
)

// salesforceOrg takes only what the documentation of the JWT bearer flow describes. valid is
// the token that works now.
type salesforceOrg struct {
	key    signintest.Key
	url    string
	asked  int
	valid  string
	refuse bool
}

func (o *salesforceOrg) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/services/oauth2/token" {
		claims, ok := o.key.Claims(r.FormValue("assertion"))
		expires, _ := claims["exp"].(float64)
		now := float64(time.Now().Unix())
		if o.refuse || !ok || r.Method != http.MethodPost || r.FormValue("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" ||
			claims["iss"] != sfApp || claims["sub"] != sfPerson || claims["aud"] != o.url || expires <= now || expires > now+300 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":"invalid_grant","error_description":"user hasn't approved this consumer"}`)
			return
		}
		o.asked++
		o.valid = fmt.Sprintf("00Dxx!token%d", o.asked)
		_, _ = fmt.Fprintf(w, `{"access_token":%q,"scope":"api","instance_url":"https://acme.my.salesforce.com","token_type":"Bearer"}`, o.valid)
		return
	}
	if o.valid == "" || r.Header.Get("Authorization") != "Bearer "+o.valid {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `[{"message":"Session expired or invalid","errorCode":"INVALID_SESSION_ID"}]`)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/query") {
		_, _ = io.WriteString(w, sfRow)
		return
	}
	_, _ = io.WriteString(w, sfRecs)
}

func orgSettings(url, credential string) map[string]string {
	return map[string]string{
		"mode": "live", "base_url": url, "login_url": url, "client_id": sfApp, "username": sfPerson,
		"sobject_types": "Account", "credential_ref": credential,
	}
}

func openWith(t *testing.T, settings map[string]string) *Source {
	t.Helper()
	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: settings}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	return s
}

func TestThePrivateKeySignsInAndStaysHere(t *testing.T) {
	key := signintest.NewKey(t)
	for form, credential := range map[string]string{"with line breaks": key.PEM, "on one line": key.OneLine} {
		t.Run(form, func(t *testing.T) {
			org := &salesforceOrg{key: key}
			srv := signintest.Server(t, org, credential, key.OneLine)
			org.url = srv.URL
			s := openWith(t, orgSettings(srv.URL, credential))
			ctx := context.Background()

			refs, _, err := s.List(ctx, "")
			if err != nil || len(refs) != 1 {
				t.Fatalf("List = %+v, %v; want the record", refs, err)
			}
			if page, err := s.DeltaList(ctx, ""); err != nil || len(page.Changes) != 1 {
				t.Errorf("DeltaList = %+v, %v", page, err)
			}
			if _, err := s.Fetch(ctx, refs[0].DocID); err != nil {
				t.Errorf("Fetch: %v", err)
			}
			if org.asked != 1 {
				t.Errorf("%d sign-ins for three requests, want 1", org.asked)
			}

			org.valid = "" // the organization ended the session
			if acl, err := s.FetchACL(ctx, refs[0].DocID); err != nil || len(acl.ACL) != 1 {
				t.Errorf("FetchACL after the session ended = %+v, %v", acl, err)
			}
			if org.asked != 2 {
				t.Errorf("%d sign-ins after the session ended, want 2", org.asked)
			}
		})
	}
}

func TestARefusalSaysWhatSalesforceAnswered(t *testing.T) {
	key := signintest.NewKey(t)
	org := &salesforceOrg{key: key, refuse: true}
	srv := signintest.Server(t, org, key.PEM)
	s := openWith(t, orgSettings(srv.URL, key.PEM))
	_, _, err := s.List(context.Background(), "")
	if err == nil || !strings.Contains(err.Error(), "Salesforce refused the sign-in (HTTP 400): invalid_grant: user hasn't approved this consumer") {
		t.Errorf("List = %v", err)
	}
	// A sign-in that fails is not a record that was deleted: the record is asked for again.
	if _, err := s.Fetch(context.Background(), "001000000000001AAA"); err == nil || errors.Is(err, contentsource.ErrSkipDocument) {
		t.Errorf("Fetch = %v, want an error that is not a skip", err)
	}
	if _, err := s.FetchACL(context.Background(), "001000000000001AAA"); !errors.As(err, new(contentsource.ReadersUnknown)) || strings.Contains(err.Error(), "not found") {
		t.Errorf("FetchACL = %v, want the refusal", err)
	}
}

func TestAStoredTokenStillWorks(t *testing.T) {
	org := &salesforceOrg{valid: "00Dxx!stored"}
	srv := signintest.Server(t, org)
	settings := orgSettings(srv.URL, "00Dxx!stored")
	delete(settings, "client_id")
	delete(settings, "username")
	if refs, _, err := openWith(t, settings).List(context.Background(), ""); err != nil || len(refs) != 1 {
		t.Errorf("List = %+v, %v", refs, err)
	}
	if org.asked != 0 {
		t.Error("a stored token was exchanged")
	}
}

func TestAKeyWithoutTheAppOrTheUserIsRefused(t *testing.T) {
	key := signintest.NewKey(t)
	for _, missing := range []string{"client_id", "username"} {
		settings := orgSettings("https://acme.my.salesforce.com", key.PEM)
		delete(settings, missing)
		if err := New().Open(context.Background(), sdk.Config{Settings: settings}); err == nil || !strings.Contains(err.Error(), missing) {
			t.Errorf("without %s: Open = %v", missing, err)
		}
	}
}
