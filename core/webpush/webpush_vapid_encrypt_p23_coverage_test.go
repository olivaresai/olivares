// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package webpush

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

type p23StubResolver struct {
	ips []net.IP
	err error
}

func (r p23StubResolver) LookupIP(_ context.Context, _ string) ([]net.IP, error) {
	return r.ips, r.err
}

func p23ValidSubscription(t *testing.T) Subscription {
	t.Helper()
	priv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate P-256 key: %v", err)
	}
	auth := make([]byte, 16)
	for i := range auth {
		auth[i] = byte(i + 1)
	}
	return Subscription{
		Endpoint: "https://push.example.net/v1/send/abc123",
		P256dh:   base64.RawURLEncoding.EncodeToString(priv.PublicKey().Bytes()),
		Auth:     base64.RawURLEncoding.EncodeToString(auth),
	}
}

func TestValidateEndpointP23(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		endpoint string
		wantErr  bool
	}{
		{"valid https default port", "https://fcm.googleapis.com/fcm/send/token", false},
		{"valid explicit port 443", "https://updates.push.services.mozilla.com:443/wpush/v2/tok", false},
		{"empty endpoint", "", true},
		{"too long endpoint", "https://push.example.net/" + strings.Repeat("a", maxEndpoint), true},
		{"http scheme rejected", "http://push.example.net/push", true},
		{"non-443 port rejected", "https://push.example.net:8443/push", true},
		{"IPv4 literal rejected", "https://198.51.100.10/push", true},
		{"IPv6 literal rejected", "https://[2001:db8::1]/push", true},
		{"malformed URL rejected", "://bad-url", true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := ValidateEndpoint(tc.endpoint)
			if tc.wantErr {
				if !errors.Is(err, ErrEndpoint) {
					t.Fatalf("ValidateEndpoint(%q) err = %v, want ErrEndpoint", tc.endpoint, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("ValidateEndpoint(%q) unexpected err = %v", tc.endpoint, err)
			}
		})
	}
}

func TestSubscriptionValidateAndKeysP23(t *testing.T) {
	t.Parallel()

	valid := p23ValidSubscription(t)
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid subscription failed Validate(): %v", err)
	}

	badCases := []struct {
		name string
		mod  func(*Subscription)
	}{
		{"bad endpoint", func(s *Subscription) { s.Endpoint = "http://push.example.net/x" }},
		{"bad base64 p256dh", func(s *Subscription) { s.P256dh = "!!!not-base64!!!" }},
		{"non-point p256dh", func(s *Subscription) { s.P256dh = base64.RawURLEncoding.EncodeToString([]byte("short")) }},
		{"bad base64 auth", func(s *Subscription) { s.Auth = "!!!bad!!!" }},
		{"short auth secret", func(s *Subscription) { s.Auth = base64.RawURLEncoding.EncodeToString(make([]byte, 15)) }},
		{"long auth secret", func(s *Subscription) { s.Auth = base64.RawURLEncoding.EncodeToString(make([]byte, 17)) }},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			sub := valid
			tc.mod(&sub)
			if err := sub.Validate(); err == nil {
				t.Fatalf("expected Validate() error for %s", tc.name)
			}
		})
	}
}

func TestKeyFromSeedAndPublicKeyP23(t *testing.T) {
	t.Parallel()

	if _, err := KeyFromSeed(make([]byte, 31)); err == nil {
		t.Fatal("expected error for 31-byte seed")
	}

	seedA := bytes.Repeat([]byte{0x42}, 32)
	seedB := bytes.Repeat([]byte{0x43}, 32)

	keyA1, err := KeyFromSeed(seedA)
	if err != nil {
		t.Fatalf("KeyFromSeed(seedA) err = %v", err)
	}
	keyA2, err := KeyFromSeed(seedA)
	if err != nil {
		t.Fatalf("second KeyFromSeed(seedA) err = %v", err)
	}
	keyB, err := KeyFromSeed(seedB)
	if err != nil {
		t.Fatalf("KeyFromSeed(seedB) err = %v", err)
	}

	pubA1 := PublicKey(keyA1)
	pubA2 := PublicKey(keyA2)
	pubB := PublicKey(keyB)
	if pubA1 == "" || pubA1 != pubA2 {
		t.Fatalf("PublicKey not deterministic: %q vs %q", pubA1, pubA2)
	}
	if pubA1 == pubB {
		t.Fatal("distinct seeds produced identical VAPID public keys")
	}
	decoded, err := base64.RawURLEncoding.DecodeString(pubA1)
	if err != nil || len(decoded) != 65 || decoded[0] != 0x04 {
		t.Fatalf("decoded public key len=%d err=%v, want 65-byte uncompressed P-256 point", len(decoded), err)
	}
	if got := NewSender(keyA1).PublicKey(); got != pubA1 {
		t.Fatalf("Sender.PublicKey() = %q, want %q", got, pubA1)
	}
}

func TestEncryptBoundsAndHeaderLayoutP23(t *testing.T) {
	t.Parallel()

	sub := p23ValidSubscription(t)

	if _, err := Encrypt(sub, make([]byte, MaxPayload+1)); !errors.Is(err, ErrPayloadTooLarge) {
		t.Fatalf("Encrypt(MaxPayload+1) err = %v, want ErrPayloadTooLarge", err)
	}

	asPriv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	salt := bytes.Repeat([]byte{0xab}, 16)

	for _, size := range []int{0, 64, MaxPayload} {
		payload := bytes.Repeat([]byte{'z'}, size)
		c1, err := encrypt(sub, payload, asPriv, salt)
		if err != nil {
			t.Fatalf("encrypt(size=%d) err = %v", size, err)
		}
		c2, err := encrypt(sub, payload, asPriv, salt)
		if err != nil {
			t.Fatalf("second encrypt(size=%d) err = %v", size, err)
		}
		if !bytes.Equal(c1, c2) {
			t.Fatalf("deterministic encrypt(size=%d) differed", size)
		}
		if !bytes.Equal(c1[:16], salt) {
			t.Fatalf("salt header mismatch")
		}
		if rs := binary.BigEndian.Uint32(c1[16:20]); rs != recordSize {
			t.Fatalf("recordSize = %d, want %d", rs, recordSize)
		}
		if idlen := int(c1[20]); idlen != 65 {
			t.Fatalf("key id len = %d, want 65", idlen)
		}
		wantTotal := 21 + 65 + size + 1 + 16
		if len(c1) != wantTotal {
			t.Fatalf("ciphertext len = %d, want %d", len(c1), wantTotal)
		}
	}
}

func TestVapidHeaderP23(t *testing.T) {
	t.Parallel()

	key, err := KeyFromSeed(bytes.Repeat([]byte{0x19}, 32))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 7, 1, 8, 30, 0, 0, time.UTC)
	hdr, err := vapidHeader(key, Subject, "https://push.example.net/v2/device/secret-cap?foo=1", now)
	if err != nil {
		t.Fatalf("vapidHeader() err = %v", err)
	}
	if !strings.HasPrefix(hdr, "vapid t=") {
		t.Fatalf("unexpected header prefix: %q", hdr)
	}
	parts := strings.Split(strings.TrimPrefix(hdr, "vapid t="), ", k=")
	if len(parts) != 2 {
		t.Fatalf("unexpected header format: %q", hdr)
	}
	if parts[1] != PublicKey(key) {
		t.Fatalf("header k = %q, want %q", parts[1], PublicKey(key))
	}

	parsed, err := jwt.ParseSigned(parts[0], []jose.SignatureAlgorithm{jose.ES256})
	if err != nil {
		t.Fatalf("jwt.ParseSigned() err = %v", err)
	}
	var claims jwt.Claims
	if err := parsed.Claims(&key.PublicKey, &claims); err != nil {
		t.Fatalf("verify JWT signature err = %v", err)
	}
	if claims.Subject != Subject {
		t.Fatalf("sub = %q, want %q", claims.Subject, Subject)
	}
	if len(claims.Audience) != 1 || claims.Audience[0] != "https://push.example.net" {
		t.Fatalf("aud = %v, want [https://push.example.net]", claims.Audience)
	}
	wantExp := jwt.NewNumericDate(now.Add(tokenLifetime))
	if claims.Expiry == nil || *claims.Expiry != *wantExp {
		t.Fatalf("exp = %v, want %v", claims.Expiry, wantExp)
	}
}

func TestSenderSendPreNetworkGuardsP23(t *testing.T) {
	t.Parallel()

	key, err := KeyFromSeed(bytes.Repeat([]byte{0x55}, 32))
	if err != nil {
		t.Fatal(err)
	}
	sub := p23ValidSubscription(t)
	ctx := context.Background()

	t.Run("rejects invalid endpoint", func(t *testing.T) {
		t.Parallel()
		s := NewSender(key)
		bad := sub
		bad.Endpoint = "http://push.example.net/push"
		if err := s.Send(ctx, bad, []byte("hi"), Options{}); !errors.Is(err, ErrEndpoint) {
			t.Fatalf("err = %v, want ErrEndpoint", err)
		}
	})

	t.Run("rejects oversized payload", func(t *testing.T) {
		t.Parallel()
		s := NewSender(key)
		if err := s.Send(ctx, sub, make([]byte, MaxPayload+1), Options{}); !errors.Is(err, ErrPayloadTooLarge) {
			t.Fatalf("err = %v, want ErrPayloadTooLarge", err)
		}
	})

	t.Run("rejects unresolved host", func(t *testing.T) {
		t.Parallel()
		s := NewSender(key)
		s.resolver = p23StubResolver{err: errors.New("dns failure")}
		err := s.Send(ctx, sub, []byte("hi"), Options{})
		if err == nil || !strings.Contains(err.Error(), "did not resolve") {
			t.Fatalf("err = %v, want did not resolve", err)
		}
	})

	t.Run("rejects reserved resolved IP without dialing", func(t *testing.T) {
		t.Parallel()
		s := NewSender(key)
		s.resolver = p23StubResolver{ips: []net.IP{net.ParseIP("127.0.0.1")}}
		err := s.Send(ctx, sub, []byte("hi"), Options{})
		if !errors.Is(err, ErrEndpoint) || !strings.Contains(err.Error(), "reserved address") {
			t.Fatalf("err = %v, want ErrEndpoint reserved address", err)
		}
	})
}
