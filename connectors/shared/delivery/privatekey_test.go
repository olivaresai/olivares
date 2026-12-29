// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package delivery

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/keyguard"
)

func TestGuardClientKeepsTheClientAndRefusesAPrivateKey(t *testing.T) {
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	key := base64.StdEncoding.EncodeToString(der)
	if !IsPrivateKey(key) || IsPrivateKey("a-token") {
		t.Fatal("IsPrivateKey does not tell a key from a token")
	}

	received := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received++
		http.Redirect(w, r, "https://elsewhere.example.com/", http.StatusFound)
	}))
	defer server.Close()
	given := &http.Client{Timeout: time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	client := GuardClient(given)
	if client.Timeout != given.Timeout || given.Transport != nil {
		t.Errorf("GuardClient lost the timeout or changed the client it was given: %+v, %+v", client, given)
	}
	for credential, want := range map[string]error{"a-token": nil, key: keyguard.ErrPrivateKey} {
		req, err := http.NewRequest(http.MethodGet, server.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+credential)
		resp, err := client.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusFound {
				t.Errorf("status %d: the client followed a redirect its own policy does not", resp.StatusCode)
			}
		}
		if !errors.Is(err, want) {
			t.Errorf("a %d-byte credential: %v, want %v", len(credential), err, want)
		}
	}
	if received != 1 {
		t.Errorf("the server got %d requests, want only the one with the token", received)
	}
}
