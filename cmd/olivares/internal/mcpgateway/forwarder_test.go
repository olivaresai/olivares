// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package mcpgateway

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

	mcpc "github.com/olivaresai/olivares/connectors/mcp"
	"github.com/olivaresai/olivares/connectors/shared/delivery"
)

type fixedCredProvider string

func (p fixedCredProvider) Credential(context.Context, string) (string, error) {
	return string(p), nil
}

// An upstream MCP server is never sent a private key given as its credential, whichever client the
// forwarder was given, and the caller is told that nothing was sent.
func TestUpstreamForwarderRefusesAPrivateKey(t *testing.T) {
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
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
	}))
	defer server.Close()

	for name, client := range map[string]*http.Client{
		"none": nil,
		"a complete client": {Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true},
			CheckRedirect: refuseMCPForwardRedirect},
	} {
		f := &UpstreamForwarder{URL: server.URL, Client: client, CredProv: fixedCredProvider("Bearer " + key)}
		res, err := f.Forward(context.Background(), mcpc.UpstreamRequest{Method: "tools/list", Params: []byte(`{}`)})
		if !errors.Is(err, delivery.ErrPrivateKey) || res.State != mcpc.DispatchNotSent || strings.Contains(err.Error(), key[:16]) {
			t.Errorf("%s: a request with a key as its credential = %v, %v; want it refused as not sent, saying nothing of the key", name, res.State, err)
		}
		err = f.Listen(context.Background(), mcpc.SubscriptionListenRequest{Filter: mcpc.SubscriptionFilter{ToolsListChanged: true}},
			func(mcpc.SubscriptionEvent) error { return nil })
		if !errors.Is(err, delivery.ErrPrivateKey) || strings.Contains(err.Error(), key[:16]) {
			t.Errorf("%s: a subscription with a key as its credential = %v; want it refused, saying nothing of the key", name, err)
		}
		if received.Load() != 0 {
			t.Fatalf("%s: the upstream received %d requests that carry the key", name, received.Load())
		}
		f.CredProv = fixedCredProvider("Bearer upstream-token-0123456789")
		if res, err := f.Forward(context.Background(), mcpc.UpstreamRequest{Method: "tools/list", Params: []byte(`{}`)}); err != nil || res.State != mcpc.DispatchCompleted {
			t.Errorf("%s: a token = %v, %v; want it sent", name, res.State, err)
		}
		received.Store(0)
	}
}
