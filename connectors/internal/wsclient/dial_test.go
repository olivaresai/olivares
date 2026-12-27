// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package wsclient

import (
	"context"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/olivaresai/olivares/sdk/netbind"
)

// The process's outbound guard (the air-gap fence) decides every dial, in clear and over TLS.
func TestDialAsksTheOutboundGuard(t *testing.T) {
	refused := errors.New("refused by the guard")
	netbind.RegisterOutboundDialerWrapper(func(netbind.DialContextFunc) netbind.DialContextFunc {
		return func(context.Context, string, string) (net.Conn, error) { return nil, refused }
	})
	t.Cleanup(func() { netbind.RegisterOutboundDialerWrapper(nil) })
	ctx, cancel := testContext(t)
	defer cancel()
	for _, target := range []string{"ws://192.0.2.10/", "wss://192.0.2.10/"} {
		_, err := Dial(ctx, target, nil, Options{})
		assert.ErrorIs(t, err, refused, target)
	}
}

// wss connects to a server whose certificate the caller's roots sign, and to no other.
func TestDialTLSVerifiesTheServer(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Upgrade", "websocket")
		w.Header().Set("Connection", "Upgrade")
		w.Header().Set("Sec-WebSocket-Accept", testAcceptKey(r.Header.Get("Sec-WebSocket-Key")))
		w.WriteHeader(http.StatusSwitchingProtocols)
	}))
	t.Cleanup(srv.Close)
	ctx, cancel := testContext(t)
	defer cancel()
	target := "wss" + strings.TrimPrefix(srv.URL, "https")

	c, err := Dial(ctx, target, nil, Options{TLSConfig: srv.Client().Transport.(*http.Transport).TLSClientConfig})
	require.NoError(t, err)
	_ = c.Close()

	_, err = Dial(ctx, target, nil, Options{})
	var unknown x509.UnknownAuthorityError
	require.ErrorAs(t, err, &unknown)
}
