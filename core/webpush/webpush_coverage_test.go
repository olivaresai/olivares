// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package webpush

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"net"
	"net/http"
	"strings"
	"testing"
)

type stubResolver struct {
	ips []net.IP
	err error
}

func (s stubResolver) LookupIP(context.Context, string) ([]net.IP, error) {
	return s.ips, s.err
}

func TestValidateEndpointEdgeCases(t *testing.T) {
	const prefix = "https://push.example.net/"
	exactMax := prefix + strings.Repeat("a", maxEndpoint-len(prefix))
	overMax := exactMax + "b"

	cases := []struct {
		name     string
		endpoint string
		wantErr  bool
	}{
		{name: "explicit port 443", endpoint: "https://push.example.net:443/wpush/v2/abc", wantErr: false},
		{name: "non-443 port rejected", endpoint: "https://push.example.net:8443/wpush/v2/abc", wantErr: true},
		{name: "ipv6 literal rejected", endpoint: "https://[2001:db8::1]/push", wantErr: true},
		{name: "exact max length accepted", endpoint: exactMax, wantErr: false},
		{name: "over max length rejected", endpoint: overMax, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateEndpoint(tc.endpoint)
			if (err != nil) != tc.wantErr {
				t.Fatalf("ValidateEndpoint err = %v, wantErr=%v", err, tc.wantErr)
			}
			if tc.wantErr && !errors.Is(err, ErrEndpoint) {
				t.Fatalf("err = %v, want errors.Is(err, ErrEndpoint)", err)
			}
		})
	}
}

func TestSubscriptionValidateAuthAndKeyEdgeCases(t *testing.T) {
	_, _, good := newUA(t)
	good.Endpoint = "https://push.example.net/wpush/v2/ok"

	cases := []struct {
		name    string
		sub     Subscription
		wantErr bool
	}{
		{name: "valid subscription", sub: good, wantErr: false},
		{
			name:    "invalid base64 auth",
			sub:     Subscription{Endpoint: good.Endpoint, P256dh: good.P256dh, Auth: "not!base64!"},
			wantErr: true,
		},
		{
			name:    "15-byte auth rejected",
			sub:     Subscription{Endpoint: good.Endpoint, P256dh: good.P256dh, Auth: base64.RawURLEncoding.EncodeToString(make([]byte, 15))},
			wantErr: true,
		},
		{
			name:    "17-byte auth rejected",
			sub:     Subscription{Endpoint: good.Endpoint, P256dh: good.P256dh, Auth: base64.RawURLEncoding.EncodeToString(make([]byte, 17))},
			wantErr: true,
		},
		{
			name:    "invalid base64 p256dh",
			sub:     Subscription{Endpoint: good.Endpoint, P256dh: "***invalid***", Auth: good.Auth},
			wantErr: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.sub.Validate()
			if (err != nil) != tc.wantErr {
				t.Fatalf("Validate() err = %v, wantErr=%v", err, tc.wantErr)
			}
		})
	}
}

func TestEncryptBoundaryPayloads(t *testing.T) {
	uaPriv, auth, sub := newUA(t)
	sub.Endpoint = "https://push.example.net/boundary"

	cases := []struct {
		name    string
		payload []byte
	}{
		{name: "empty payload", payload: []byte{}},
		{name: "single byte", payload: []byte("x")},
		{name: "exact max payload", payload: bytes.Repeat([]byte("m"), MaxPayload)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body, err := Encrypt(sub, tc.payload)
			if err != nil {
				t.Fatalf("Encrypt(%s): %v", tc.name, err)
			}
			got := decrypt(t, uaPriv, auth, body)
			if !bytes.Equal(got, tc.payload) {
				t.Fatalf("decrypted len=%d, want len=%d", len(got), len(tc.payload))
			}
		})
	}
}

func TestKeyFromSeedLengthsAndSenderPublicKey(t *testing.T) {
	cases := []struct {
		name    string
		seedLen int
		wantErr bool
	}{
		{name: "empty seed", seedLen: 0, wantErr: true},
		{name: "31-byte seed", seedLen: 31, wantErr: true},
		{name: "32-byte seed", seedLen: 32, wantErr: false},
		{name: "64-byte seed", seedLen: 64, wantErr: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			key, err := KeyFromSeed(bytes.Repeat([]byte{0x42}, tc.seedLen))
			if (err != nil) != tc.wantErr {
				t.Fatalf("KeyFromSeed(len=%d) err = %v, wantErr=%v", tc.seedLen, err, tc.wantErr)
			}
			if !tc.wantErr {
				snd := NewSender(key)
				if got, want := snd.PublicKey(), PublicKey(key); got != want || got == "" {
					t.Fatalf("Sender.PublicKey() = %q, want %q", got, want)
				}
			}
		})
	}
}

func TestSendResolverAndHeaderEdgeCases(t *testing.T) {
	t.Run("zero TTL and empty urgency omits Urgency header", func(t *testing.T) {
		svc := newService(t, http.StatusCreated)
		snd := loopbackSender(t, svc)
		_, _, sub := newUA(t)
		sub.Endpoint = svc.srv.URL + "/push/zero"
		if err := snd.Send(context.Background(), sub, []byte("ok"), Options{}); err != nil {
			t.Fatalf("Send: %v", err)
		}
		if got := svc.req.Header.Get("TTL"); got != "0" {
			t.Fatalf("TTL = %q, want 0", got)
		}
		if got := svc.req.Header.Get("Urgency"); got != "" {
			t.Fatalf("Urgency = %q, want empty", got)
		}
	})

	t.Run("normal urgency sets Urgency header", func(t *testing.T) {
		svc := newService(t, http.StatusCreated)
		snd := loopbackSender(t, svc)
		_, _, sub := newUA(t)
		sub.Endpoint = svc.srv.URL + "/push/normal"
		if err := snd.Send(context.Background(), sub, []byte("ok"), Options{Urgency: UrgencyNormal}); err != nil {
			t.Fatalf("Send: %v", err)
		}
		if got := svc.req.Header.Get("Urgency"); got != string(UrgencyNormal) {
			t.Fatalf("Urgency = %q, want %q", got, UrgencyNormal)
		}
	})

	key, err := KeyFromSeed(bytes.Repeat([]byte{0x11}, 32))
	if err != nil {
		t.Fatal(err)
	}
	_, _, sub := newUA(t)
	sub.Endpoint = "https://push.example.net/wpush/v2/test"

	resolverCases := []struct {
		name      string
		resolver  stubResolver
		wantIsErr error
		wantSub   string
	}{
		{
			name:     "resolver error",
			resolver: stubResolver{err: errors.New("dns failure")},
			wantSub:  "did not resolve",
		},
		{
			name:     "resolver returns empty IPs",
			resolver: stubResolver{ips: nil},
			wantSub:  "did not resolve",
		},
		{
			name:      "resolver returns reserved IP",
			resolver:  stubResolver{ips: []net.IP{net.ParseIP("10.0.0.1")}},
			wantIsErr: ErrEndpoint,
			wantSub:   "reserved address",
		},
	}
	for _, tc := range resolverCases {
		t.Run(tc.name, func(t *testing.T) {
			snd := NewSender(key)
			snd.resolver = tc.resolver
			err := snd.Send(context.Background(), sub, []byte("msg"), Options{})
			if err == nil {
				t.Fatal("expected Send error, got nil")
			}
			if tc.wantIsErr != nil && !errors.Is(err, tc.wantIsErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantIsErr)
			}
			if tc.wantSub != "" && !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("err = %q, want substring %q", err.Error(), tc.wantSub)
			}
		})
	}

	t.Run("anyPort still rejects non-https scheme", func(t *testing.T) {
		snd := NewSender(key)
		snd.anyPort = true
		httpSub := sub
		httpSub.Endpoint = "http://push.example.net:8080/wpush"
		if err := snd.Send(context.Background(), httpSub, []byte("msg"), Options{}); !errors.Is(err, ErrEndpoint) {
			t.Fatalf("Send(http) err = %v, want ErrEndpoint", err)
		}
	})
}
