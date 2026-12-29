// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package delivery

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/keyguard"
)

// A private key given to a setting that is sent as it is stays here, whichever client the
// connector was given: the engine's guarded one has its own timeout, transport and redirect
// policy, so New leaves it as it is. A key a connector puts in the body is refused by what the
// connector declares, and a key in the text of an alert is a document's, which is delivered.
func TestSendRefusesAPrivateKeyWhicheverClientItHas(t *testing.T) {
	ec, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(ec)
	if err != nil {
		t.Fatal(err)
	}
	block := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	line := base64.StdEncoding.EncodeToString(der)

	var received atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		received.Add(1)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()
	// As core/egress.GuardedClient builds one: nothing is left for New to fill in.
	complete := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	for client, doer := range map[string]Doer{"none": nil, "a complete client": complete, "a doer of its own": doerFuncP56(complete.Do)} {
		send := New(doer, Options{MaxAttempts: 3, BaseDelay: time.Millisecond}).Send
		for what, request := range map[string]Request{
			"a bearer token":    {URL: server.URL, Header: map[string]string{"Authorization": "Bearer " + line}},
			"a basic password":  {URL: server.URL, Header: map[string]string{"Authorization": "Basic " + base64.StdEncoding.EncodeToString([]byte("user:"+block))}},
			"an API key header": {URL: server.URL, Header: map[string]string{"X-Api-Key": strings.ReplaceAll(block, "\n", `\n`)}},
			"a query parameter": {URL: server.URL + "/?key=" + strings.ReplaceAll(strings.ReplaceAll(line, "+", "%2B"), "/", "%2F")},
			"a body credential": {URL: server.URL, Credentials: []string{"events", block}, Body: []byte(`{}`)},
		} {
			before := received.Load()
			result, err := send(context.Background(), request)
			if !errors.Is(err, keyguard.ErrPrivateKey) || result.Attempts != 1 || received.Load() != before {
				t.Errorf("%s, %s: %v after %d attempts, %d requests received; want it refused at once", client, what, err, result.Attempts, received.Load()-before)
			}
			if err != nil && strings.Contains(err.Error(), line[:16]) {
				t.Errorf("%s, %s: the refusal says part of the key", client, what)
			}
		}
		before := received.Load()
		if _, err := send(context.Background(), Request{URL: server.URL, Credentials: []string{"routing-key"}, Body: []byte("an alert about a leaked key:\n" + block)}); err != nil || received.Load() != before+1 {
			t.Errorf("%s: an alert that quotes a key = %v; want it delivered", client, err)
		}
	}
}
