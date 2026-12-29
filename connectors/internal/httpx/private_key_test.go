// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package httpx

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/keyguard"
)

// A directory is never sent a private key, whichever client the source was given: one that has
// its own timeout, transport and redirect policy is left as it is by New.
func TestReadsRefuseAPrivateKeyWhicheverClientTheyHave(t *testing.T) {
	ec, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(ec)
	if err != nil {
		t.Fatal(err)
	}
	key := base64.StdEncoding.EncodeToString(der)

	var received atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		received.Add(1)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()
	complete := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	for client, doer := range map[string]Doer{"none": nil, "a complete client": complete, "a doer of its own": doerFuncP56(complete.Do)} {
		refused := New(server.URL, doer, func(req *http.Request) { req.Header.Set("X-Vault-Token", key) }, nil)
		if err := refused.GetJSON(context.Background(), "/users", nil, nil); !errors.Is(err, keyguard.ErrPrivateKey) || strings.Contains(err.Error(), key[:16]) {
			t.Errorf("%s: GetJSON with a key as its token = %v; want it refused, saying nothing of the key", client, err)
		}
		resp, err := refused.GetRaw(context.Background(), "/users", nil)
		if !errors.Is(err, keyguard.ErrPrivateKey) {
			t.Errorf("%s: GetRaw with a key as its token = %v; want it refused", client, err)
		}
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		if received.Load() != 0 {
			t.Fatalf("%s: the directory received %d requests that carry the key", client, received.Load())
		}
		if err := New(server.URL, doer, func(req *http.Request) { req.Header.Set("X-Vault-Token", "hvs.token") }, nil).GetJSON(context.Background(), "/users", nil, nil); err != nil {
			t.Errorf("%s: a token = %v; want it sent", client, err)
		}
		received.Store(0)
	}
}
